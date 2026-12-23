import { Trans, useLingui } from "@lingui/react/macro"
import {
	KeyRoundIcon,
	LoaderCircleIcon,
	LockIcon,
	RadarIcon,
	RadioTowerIcon,
	RefreshCwIcon,
	Trash2Icon,
} from "lucide-react"
import { memo, useCallback, useEffect, useMemo, useState } from "react"
import { DeviceWebLink } from "@/components/device-web-link"
import { FeatureGate, FeatureSwitch } from "@/components/feature-switch"
import { FooterRepoLink } from "@/components/footer-repo-link"
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { toast } from "@/components/ui/use-toast"
import { isReadOnlyUser, pb } from "@/lib/api"
import { cn } from "@/lib/utils"

/** One MQTT broker found on the operator's network (fork addition). */
interface MqttTopic {
	name: string
	payload?: string
	retained?: boolean
}
interface MqttDeviceRecord {
	id: string
	system: string
	ip: string
	port: number
	tls: boolean
	status: "open" | "auth" | "offline"
	anonymous: boolean
	needs_auth: boolean
	auth_used: string
	proto: string
	broker: string
	version: string
	uptime: string
	clients: number
	subs: number
	retained: number
	messages: number
	sys_access: boolean
	topic_count: number
	topics?: MqttTopic[]
	mac: string
	maker: string
	name: string
	error: string
	last_seen: number
}

interface ScanState {
	running: boolean
	started?: number
	finished?: number
	agents: number
	hosts: number
	scanned: number
	found: number
	notes?: string[]
	checked?: number
	every: number
}

function StatusBadge({ s }: { s: MqttDeviceRecord }) {
	if (s.status === "open") {
		return (
			<Badge variant="outline" className="border-green-600/40 text-green-600">
				<Trans>Open</Trans>
			</Badge>
		)
	}
	if (s.status === "auth") {
		return (
			<Badge variant="outline" className="border-amber-500/40 text-amber-600">
				<LockIcon className="size-3 me-1" />
				<Trans>Needs auth</Trans>
			</Badge>
		)
	}
	return (
		<Badge variant="outline" className="text-muted-foreground">
			<Trans>Offline</Trans>
		</Badge>
	)
}

function MqttTable() {
	const [devices, setDevices] = useState<MqttDeviceRecord[] | null>(null)
	const [scan, setScan] = useState<ScanState | null>(null)
	const [error, setError] = useState("")
	const [openId, setOpenId] = useState("")
	const readOnly = isReadOnlyUser()

	const load = useCallback(async () => {
		try {
			const list = await pb.collection<MqttDeviceRecord>("mqtt_devices").getFullList({
				sort: "-status,ip",
				requestKey: "mqtt-devices",
			})
			setDevices(list)
		} catch (e) {
			if (!(e as { isAbort?: boolean })?.isAbort) setDevices([])
		}
	}, [])

	useEffect(() => {
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [load])

	// poll the scan while it runs
	useEffect(() => {
		let stop = false
		let timer: ReturnType<typeof setTimeout>
		const poll = async () => {
			try {
				const s = await pb.send<ScanState>("/api/beszel/mqtt/scan", {})
				if (stop) return
				setScan((prev) => {
					if (prev?.running && !s.running) load()
					else if (s.running && prev && s.found !== prev.found) load()
					return s
				})
				timer = setTimeout(poll, s.running ? 3000 : 60_000)
			} catch {
				if (!stop) timer = setTimeout(poll, 60_000)
			}
		}
		poll()
		return () => {
			stop = true
			clearTimeout(timer)
		}
	}, [load])

	const discover = async () => {
		setError("")
		try {
			const s = await pb.send<ScanState>("/api/beszel/mqtt/scan", { method: "POST" })
			setScan(s)
			setTimeout(async () => {
				try {
					setScan(await pb.send<ScanState>("/api/beszel/mqtt/scan", {}))
				} catch {
					// next poll
				}
			}, 3000)
		} catch (e) {
			const x = e as { response?: { message?: string }; message?: string }
			setError(x?.response?.message || x?.message || String(e))
		}
	}

	const open = useMemo(() => (devices ?? []).find((d) => d.id === openId) ?? null, [devices, openId])
	const counts = useMemo(() => {
		const c = { open: 0, auth: 0, offline: 0 }
		for (const d of devices ?? []) c[d.status]++
		return c
	}, [devices])

	const running = scan?.running
	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-4">
				<div className="flex flex-wrap items-end justify-between gap-3">
					<div>
						<CardTitle className="mb-2 flex items-center gap-3">
							<Trans>MQTT</Trans>
							<FeatureSwitch name="mqtt" />
						</CardTitle>
						<CardDescription className="max-w-2xl">
							<Trans>
								MQTT brokers on your network, found by probing the addresses in the Nodes list. Each probe tries an
								anonymous connection and then a few well-known broker defaults, the way SNMP discovery tries the public
								community. A broker that refuses them is marked "Needs auth" so you can add its credentials.
							</Trans>
						</CardDescription>
						{devices && devices.length > 0 && (
							<p className="text-xs text-muted-foreground mt-2">
								<Trans>
									{counts.open} open · {counts.auth} need auth · {counts.offline} offline
								</Trans>
							</p>
						)}
					</div>
					{!readOnly && (
						<Button variant="outline" onClick={discover} disabled={running}>
							{running ? <LoaderCircleIcon className="size-4 me-1.5 animate-spin" /> : <RadarIcon className="size-4 me-1.5" />}
							{running ? <Trans>Discovering…</Trans> : <Trans>Discover</Trans>}
						</Button>
					)}
				</div>
				{running && (
					<p className="text-xs text-muted-foreground mt-2">
						<Trans>
							Probing {scan?.scanned} of {scan?.hosts} addresses across {scan?.agents} agents…
						</Trans>
					</p>
				)}
				{error && <p className="text-sm text-red-500 mt-2">{error}</p>}
				{scan?.notes?.map((n) => (
					<p key={n} className="text-xs text-amber-600 mt-1">
						{n}
					</p>
				))}
			</CardHeader>

			{devices === null ? (
				<LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto my-16" />
			) : devices.length === 0 ? (
				<p className="text-sm text-muted-foreground px-2 py-10 text-center max-w-xl mx-auto">
					<Trans>
						No MQTT brokers found yet. Make sure the Nodes list has addresses to probe, then run Discover. Brokers
						usually listen on port 1883, or 8883 for TLS.
					</Trans>
				</p>
			) : (
				<div className="rounded-md border overflow-hidden">
					<Table>
						<TableHeader>
							<TableRow>
								<TableHead>
									<Trans>Address</Trans>
								</TableHead>
								<TableHead>
									<Trans>Device</Trans>
								</TableHead>
								<TableHead>
									<Trans>Status</Trans>
								</TableHead>
								<TableHead>
									<Trans>Broker</Trans>
								</TableHead>
								<TableHead className="text-end">
									<Trans>Clients</Trans>
								</TableHead>
								<TableHead className="text-end">
									<Trans>Topics</Trans>
								</TableHead>
								<TableHead>
									<Trans>Auth</Trans>
								</TableHead>
							</TableRow>
						</TableHeader>
						<TableBody>
							{devices.map((d) => (
								<TableRow key={d.id} className="cursor-pointer" onClick={() => setOpenId(d.id)}>
									<TableCell className="font-mono text-[0.8rem]">
										<DeviceWebLink host={d.ip} />
										{d.tls && <span className="ms-1.5 text-[0.7rem] text-muted-foreground">TLS</span>}
									</TableCell>
									<TableCell>
										<div className="text-sm">{d.name || d.maker || "—"}</div>
										{d.mac && <div className="font-mono text-[0.7rem] text-muted-foreground">{d.mac}</div>}
									</TableCell>
									<TableCell>
										<StatusBadge s={d} />
									</TableCell>
									<TableCell className="text-sm">
										{d.broker || "—"}
										{d.version && <div className="text-[0.7rem] text-muted-foreground truncate max-w-[16rem]">{d.version}</div>}
									</TableCell>
									<TableCell className="text-end tabular-nums text-sm">{d.status === "open" ? d.clients : "—"}</TableCell>
									<TableCell className="text-end tabular-nums text-sm">{d.status === "open" ? d.topic_count : "—"}</TableCell>
									<TableCell className="text-sm">
										{d.status === "open" ? (
											d.anonymous ? (
												<span className="text-muted-foreground"><Trans>anonymous</Trans></span>
											) : (
												<span className="inline-flex items-center gap-1">
													<KeyRoundIcon className="size-3" />
													{d.auth_used}
												</span>
											)
										) : d.needs_auth ? (
											<span className="text-amber-600"><Trans>required</Trans></span>
										) : (
											"—"
										)}
									</TableCell>
								</TableRow>
							))}
						</TableBody>
					</Table>
				</div>
			)}

			<MqttSheet device={open} onClose={() => setOpenId("")} onChanged={load} readOnly={readOnly} />
		</Card>
	)
}

function MqttSheet({
	device,
	onClose,
	onChanged,
	readOnly,
}: {
	device: MqttDeviceRecord | null
	onClose: () => void
	onChanged: () => void
	readOnly: boolean
}) {
	const { t } = useLingui()
	const [username, setUsername] = useState("")
	const [password, setPassword] = useState("")
	const [busy, setBusy] = useState(false)
	const [confirmDelete, setConfirmDelete] = useState(false)

	useEffect(() => {
		setUsername("")
		setPassword("")
	}, [device?.id])

	if (!device) return null

	const check = async (save: boolean) => {
		setBusy(true)
		try {
			await pb.send(`/api/beszel/mqtt/device/${device.id}/check`, {
				method: "POST",
				body: save ? { username, password, save: true } : {},
			})
			setTimeout(onChanged, 500)
			toast({ title: t`Done`, description: save ? t`Credentials saved and broker re-read.` : t`Broker re-read.` })
		} catch (e) {
			toast({ title: t`Error`, description: (e as Error).message, variant: "destructive" })
		} finally {
			setBusy(false)
		}
	}

	const del = async () => {
		setBusy(true)
		try {
			await pb.send(`/api/beszel/mqtt/device/${device.id}`, { method: "DELETE" })
			setConfirmDelete(false)
			onClose()
			setTimeout(onChanged, 300)
		} catch (e) {
			toast({ title: t`Error`, description: (e as Error).message, variant: "destructive" })
		} finally {
			setBusy(false)
		}
	}

	const row = (label: React.ReactNode, value: React.ReactNode) =>
		value ? (
			<div className="flex justify-between gap-4 py-1.5 border-b border-border/50 text-sm">
				<span className="text-muted-foreground">{label}</span>
				<span className="text-end">{value}</span>
			</div>
		) : null

	return (
		<Sheet open={!!device} onOpenChange={(o) => !o && onClose()}>
			<SheetContent className="overflow-y-auto w-full sm:max-w-lg">
				<SheetHeader>
					<SheetTitle className="flex items-center gap-2">
						<RadioTowerIcon className="size-5" />
						{device.name || device.ip}
					</SheetTitle>
					<SheetDescription>
						<DeviceWebLink host={device.ip} /> · <Trans>port</Trans> {device.port}
						{device.tls && " · TLS"}
					</SheetDescription>
				</SheetHeader>

				<div className="mt-5">
					<div className="flex items-center gap-2 mb-3">
						<StatusBadge s={device} />
						{!readOnly && (
							<Button variant="outline" size="sm" onClick={() => check(false)} disabled={busy}>
								<RefreshCwIcon className={cn("size-3.5 me-1.5", busy && "animate-spin")} />
								<Trans>Read now</Trans>
							</Button>
						)}
					</div>

					{device.error && <p className="text-sm text-red-500 mb-3">{device.error}</p>}

					{device.status === "open" && (
						<div className="mb-5">
							<h4 className="font-medium mb-1.5">
								<Trans>Overview</Trans>
							</h4>
							{row(<Trans>Broker</Trans>, device.broker)}
							{row(<Trans>Version</Trans>, device.version)}
							{row(<Trans>Protocol</Trans>, device.proto)}
							{row(<Trans>Uptime</Trans>, device.uptime)}
							{row(<Trans>Connected clients</Trans>, device.sys_access ? device.clients : null)}
							{row(<Trans>Subscriptions</Trans>, device.sys_access ? device.subs : null)}
							{row(<Trans>Retained messages</Trans>, device.sys_access ? device.retained : null)}
							{row(<Trans>Topics seen</Trans>, device.topic_count)}
							{row(
								<Trans>Connected as</Trans>,
								device.anonymous ? <Trans>anonymous</Trans> : device.auth_used
							)}
							{row("$SYS", device.sys_access ? <Trans>readable</Trans> : <Trans>not readable</Trans>)}
							{row(<Trans>MAC</Trans>, device.mac && <span className="font-mono text-xs">{device.mac}</span>)}
							{row(<Trans>Maker</Trans>, device.maker)}
						</div>
					)}

					{device.status === "open" && device.topics && device.topics.length > 0 && (
						<div className="mb-5">
							<h4 className="font-medium mb-1.5">
								<Trans>Topics</Trans>{" "}
								<span className="text-xs font-normal text-muted-foreground">
									(<Trans>sample of {device.topic_count}</Trans>)
								</span>
							</h4>
							<div className="rounded-md border divide-y divide-border/50 text-sm max-h-64 overflow-y-auto">
								{device.topics.map((tp) => (
									<div key={tp.name} className="px-2.5 py-1.5">
										<div className="font-mono text-xs break-all">
											{tp.name}
											{tp.retained && <span className="ms-1.5 text-[0.65rem] text-muted-foreground">retained</span>}
										</div>
										{tp.payload && <div className="text-xs text-muted-foreground break-all mt-0.5">{tp.payload}</div>}
									</div>
								))}
							</div>
						</div>
					)}

					{!readOnly && (device.needs_auth || device.status === "auth" || !device.anonymous) && (
						<div className="mb-5">
							<h4 className="font-medium mb-1.5 flex items-center gap-1.5">
								<KeyRoundIcon className="size-4" />
								<Trans>Credentials</Trans>
							</h4>
							<p className="text-xs text-muted-foreground mb-2">
								<Trans>
									Add the broker's own username and password. They are stored for this broker only and used on every
									re-read; they are never shown again.
								</Trans>
							</p>
							<div className="grid gap-2">
								<div className="grid gap-1">
									<Label htmlFor="mqtt-user" className="text-xs">
										<Trans>Username</Trans>
									</Label>
									<Input id="mqtt-user" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="off" />
								</div>
								<div className="grid gap-1">
									<Label htmlFor="mqtt-pass" className="text-xs">
										<Trans>Password</Trans>
									</Label>
									<Input
										id="mqtt-pass"
										type="password"
										value={password}
										onChange={(e) => setPassword(e.target.value)}
										autoComplete="new-password"
									/>
								</div>
								<Button size="sm" className="justify-self-start mt-1" disabled={busy || !username} onClick={() => check(true)}>
									<Trans>Save and connect</Trans>
								</Button>
							</div>
						</div>
					)}

					{!readOnly && (
						<Button variant="ghost" size="sm" className="text-red-600" onClick={() => setConfirmDelete(true)} disabled={busy}>
							<Trash2Icon className="size-3.5 me-1.5" />
							<Trans>Remove from list</Trans>
						</Button>
					)}
				</div>

				<AlertDialog open={confirmDelete} onOpenChange={setConfirmDelete}>
					<AlertDialogContent>
						<AlertDialogHeader>
							<AlertDialogTitle>
								<Trans>Remove this broker?</Trans>
							</AlertDialogTitle>
							<AlertDialogDescription>
								<Trans>
									It will be taken off the list. A later Discover will find it again if it still answers.
								</Trans>
							</AlertDialogDescription>
						</AlertDialogHeader>
						<AlertDialogFooter>
							<AlertDialogCancel>
								<Trans>Cancel</Trans>
							</AlertDialogCancel>
							<AlertDialogAction onClick={del} className="bg-red-600 hover:bg-red-700">
								<Trans>Remove</Trans>
							</AlertDialogAction>
						</AlertDialogFooter>
					</AlertDialogContent>
				</AlertDialog>
			</SheetContent>
		</Sheet>
	)
}

/** BACnet/MQTT brokers on the operator's network (fork addition). Off by default. */
export default memo(() => {
	const { t } = useLingui()
	useEffect(() => {
		document.title = `${t`MQTT`} / Songololo`
	}, [t])
	return (
		<>
			<FeatureGate name="mqtt" title={<Trans>MQTT</Trans>}>
				<MqttTable />
			</FeatureGate>
			<FooterRepoLink />
		</>
	)
})
