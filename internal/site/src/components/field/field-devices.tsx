import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { LoaderCircleIcon, RadarIcon, RefreshCwIcon, TriangleAlertIcon } from "lucide-react"
import { useCallback, useEffect, useMemo, useState } from "react"
import { FeatureSwitch } from "@/components/feature-switch"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Switch } from "@/components/ui/switch"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { FieldDeviceSheet } from "@/components/field/field-device-sheet"
import { isReadOnlyUser, pb } from "@/lib/api"
import { $allSystemsById } from "@/lib/stores"
import { cn, formatNumber } from "@/lib/utils"

/**
 * Modbus meters (Energy page) and BACnet controllers (Cooling page) found by agent
 * scans (fork addition): green, answers with readings; orange, answers with none;
 * grey, stopped answering.
 */

export type FieldProtocol = "modbus" | "bacnet"
export type FieldKind = "energy" | "cooling"

interface Reading {
	name: string
	value: number
	unit?: string
}

interface FieldDeviceRecord {
	id: string
	protocol: FieldProtocol
	system: string
	ip: string
	port: number
	unit: number
	instance: number
	vendor: string
	model: string
	name: string
	firmware: string
	mac: string
	maker: string
	family: boolean
	status: "reading" | "online" | "offline"
	readings: Reading[] | null
	error: string
	first_seen: number
	last_seen: number
	last_reading: number
	checked: number
}

interface ScanState {
	running: boolean
	started?: number
	finished?: number
	agents: number
	done: number
	hosts: number
	scanned: number
	found: number
	notes?: string[]
	checked?: number
	every: number
}

const dot: Record<string, string> = {
	reading: "bg-green-500",
	online: "bg-orange-500",
	offline: "bg-muted-foreground/40",
}

function fmt(v: number) {
	const a = Math.abs(v)
	return a >= 1000 ? formatNumber(Math.round(v)) : a >= 100 ? v.toFixed(1) : v.toFixed(2).replace(/\.?0+$/, "")
}

/** A field device is a power meter if its readings are electrical or its model is a known
 * meter; everything else (BACnet controllers, sensors) is treated as cooling. Modbus is
 * only ever power. */
export function isPowerDevice(d: Pick<FieldDeviceRecord, "protocol" | "vendor" | "model" | "maker" | "readings">): boolean {
	if (d.protocol === "modbus") return true
	const text = `${d.vendor} ${d.model} ${d.maker}`.toLowerCase()
	if (/schneider|square ?d|powerlogic|\bpm\d{3,}|\bion\d|\biem\d|acti ?9|\bapc\b|power ?meter|energy ?meter|\bvt\b|\bct\b/.test(text))
		return true
	return (d.readings ?? []).some((r) => {
		const u = (r.unit ?? "").toLowerCase()
		const n = (r.name ?? "").toLowerCase()
		return (
			/^(kwh|kvarh|kvah|kva|kw|w|va|var|a|v|hz)$/.test(u) ||
			/energy|active power|reactive|apparent|voltage|current|frequency|power factor|\bkwh\b|\bvt\b|\bct\b/.test(n)
		)
	})
}

function deviceKind(d: FieldDeviceRecord): FieldKind {
	return isPowerDevice(d) ? "energy" : "cooling"
}

export function FieldDevices({ kind }: { kind: FieldKind }) {
	const { t } = useLingui()
	const systems = useStore($allSystemsById)
	const [devices, setDevices] = useState<FieldDeviceRecord[] | null>(null)
	const [scan, setScan] = useState<ScanState | null>(null)
	const [error, setError] = useState("")
	const [familyOnly, setFamilyOnly] = useState(true)
	const [openId, setOpenId] = useState("")
	const readOnly = isReadOnlyUser()
	const energy = kind === "energy"
	// scanning/reading and the per-protocol slider use the kind's primary protocol
	const protocol: FieldProtocol = energy ? "modbus" : "bacnet"
	const modbus = energy

	const load = useCallback(async () => {
		try {
			// load both protocols and route by what the device is: Modbus meters and any
			// BACnet device that is a power meter go to Energy, other BACnet to Cooling
			const list = await pb.collection<FieldDeviceRecord>("field_devices").getFullList({
				sort: "-family,ip,unit,instance",
				requestKey: `field-${kind}`,
			})
			setDevices(list.filter((d) => deviceKind(d) === kind))
		} catch (e) {
			if (!(e as { isAbort?: boolean })?.isAbort) setDevices([])
		}
	}, [kind])

	// devices on open and every minute; the scan every few seconds while it runs
	useEffect(() => {
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [load])
	useEffect(() => {
		let stop = false
		let timer: ReturnType<typeof setTimeout>
		const poll = async () => {
			try {
				const s = await pb.send<ScanState>(`/api/beszel/field/${protocol}/scan`, {})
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
	}, [protocol, load])

	const start = async () => {
		setError("")
		try {
			const s = await pb.send<ScanState>(`/api/beszel/field/${protocol}/scan`, { method: "POST" })
			setScan(s)
			// pick up polling quickly
			setTimeout(async () => {
				try {
					setScan(await pb.send<ScanState>(`/api/beszel/field/${protocol}/scan`, {}))
				} catch {
					// next poll
				}
			}, 3000)
		} catch (e) {
			const x = e as { response?: { message?: string }; message?: string }
			setError(x?.response?.message || x?.message || String(e))
		}
	}

	const readNow = async () => {
		try {
			await pb.send(`/api/beszel/field/${protocol}/check`, { method: "POST" })
			setTimeout(load, 15_000)
		} catch {
			// nothing to show
		}
	}

	// for Energy, a real meter is a power-family maker (Schneider…) or any BACnet power
	// meter routed here; other Modbus responders are "other makers", hidden by default
	const isFamily = useCallback((d: FieldDeviceRecord) => d.family || (energy && d.protocol === "bacnet"), [energy])
	const hasFamily = useMemo(() => devices?.some(isFamily) ?? false, [devices, isFamily])
	const shown = useMemo(
		() => (devices ?? []).filter((d) => !modbus || !familyOnly || !hasFamily || isFamily(d)),
		[devices, modbus, familyOnly, hasFamily, isFamily]
	)
	const counts = useMemo(() => {
		const c = { reading: 0, online: 0, offline: 0 }
		for (const d of shown) c[d.status] = (c[d.status] ?? 0) + 1
		return c
	}, [shown])
	const others = (devices?.length ?? 0) - (devices?.filter(isFamily).length ?? 0)

	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-4">
				<div className="flex flex-wrap items-end justify-between gap-3">
					<div className="max-w-2xl">
						<CardTitle className="mb-2 flex items-center gap-3">
							{energy ? <Trans>Power meters (Modbus / BACnet)</Trans> : <Trans>BACnet devices</Trans>}
							<FeatureSwitch name={energy ? "modbus" : "bacnet"} />
						</CardTitle>
						<CardDescription>
							{energy ? (
								<Trans>
									Power meters that answer Modbus TCP (Schneider Electric, Square D, APC and others), plus any BACnet
									device that reports energy. BACnet power meters are found by the Cooling scan and shown here. Read
									every {scan?.every ?? 5} minutes.
								</Trans>
							) : (
								<Trans>
									Cooling controllers and other non-power devices that answer BACnet/IP, found by your agents in the
									addresses the Nodes app knows and their own subnets. Read every {scan?.every ?? 15} minutes.
								</Trans>
							)}
						</CardDescription>
					</div>
					<div className="flex flex-wrap items-center gap-2">
						{modbus && hasFamily && others > 0 && (
							<div className="flex items-center gap-2 text-sm text-muted-foreground me-2">
								<Switch id="field-others" checked={!familyOnly} onCheckedChange={(on) => setFamilyOnly(!on)} />
								<label htmlFor="field-others">
									<Trans>Other makers ({others})</Trans>
								</label>
							</div>
						)}
						<Button variant="outline" className="h-9" onClick={readNow} disabled={readOnly || !devices?.length}>
							<RefreshCwIcon className="size-4 me-1.5" />
							<Trans>Read now</Trans>
						</Button>
						<Button className="h-9" onClick={start} disabled={readOnly || scan?.running}>
							{scan?.running ? (
								<LoaderCircleIcon className="size-4 me-1.5 animate-spin" />
							) : (
								<RadarIcon className="size-4 me-1.5" />
							)}
							{scan?.running ? (
								<Trans>
									Scanning {formatNumber(scan.scanned)} of {formatNumber(scan.hosts)}
								</Trans>
							) : (
								<Trans>Scan now</Trans>
							)}
						</Button>
					</div>
				</div>
				<div className="text-sm text-muted-foreground mt-3 flex flex-wrap gap-x-4 gap-y-1 items-center">
					<span className="flex items-center gap-1.5">
						<span className="size-2.5 rounded-full bg-green-500" />
						<Trans>{counts.reading} with readings</Trans>
					</span>
					<span className="flex items-center gap-1.5">
						<span className="size-2.5 rounded-full bg-orange-500" />
						<Trans>{counts.online} online, no readings</Trans>
					</span>
					{counts.offline > 0 && (
						<span className="flex items-center gap-1.5">
							<span className="size-2.5 rounded-full bg-muted-foreground/40" />
							<Trans>{counts.offline} not answering</Trans>
						</span>
					)}
					{scan?.finished && !scan.running ? (
						<span>
							<Trans>
								Last scan {new Date(scan.finished).toLocaleString()}: {formatNumber(scan.found)} found in{" "}
								{formatNumber(scan.hosts)} addresses
							</Trans>
						</span>
					) : null}
				</div>
				{error && (
					<p className="text-sm text-red-600 dark:text-red-400 mt-2 flex items-center gap-1.5">
						<TriangleAlertIcon className="size-4" />
						{error}
					</p>
				)}
				{scan?.notes?.map((n) => (
					<p key={n} className="text-xs text-muted-foreground mt-1">
						{n}
					</p>
				))}
			</CardHeader>

			{!devices ? (
				<LoaderCircleIcon className="animate-spin size-6 opacity-60 mx-auto my-8" />
			) : shown.length === 0 ? (
				<p className="text-sm text-muted-foreground text-center py-8">
					{scan?.running ? <Trans>Scanning…</Trans> : <Trans>Nothing found yet. Click Scan now.</Trans>}
				</p>
			) : (
				<div className="overflow-x-auto border rounded-md">
					<table className="w-full text-sm">
						<thead>
							<tr className="border-b text-left [&>th]:px-3 [&>th]:py-2 [&>th]:font-medium [&>th]:text-muted-foreground [&>th]:whitespace-nowrap">
								<th className="w-6" />
								<th>
									<Trans>Device</Trans>
								</th>
								<th>
									<Trans>Address</Trans>
								</th>
								<th>
									<Trans>Readings</Trans>
								</th>
								<th>
									<Trans>Agent</Trans>
								</th>
								<th className="text-end!">
									<Trans>Last reading</Trans>
								</th>
							</tr>
						</thead>
						<tbody>
							{shown.map((d) => {
								const title =
									d.status === "reading"
										? t`Answers, with readings`
										: d.status === "online"
											? t`Answers, but gives no readings over ${modbus ? "Modbus" : "BACnet"}`
											: t`Not answering since ${new Date(d.last_seen).toLocaleString()}${d.error ? `: ${d.error}` : ""}`
								return (
									<tr
										key={d.id}
										className="border-b last:border-0 align-top [&>td]:px-3 [&>td]:py-2 cursor-pointer hover:bg-accent/40"
										onClick={() => setOpenId(d.id)}
									>
										<td>
											<Tooltip>
												<TooltipTrigger asChild>
													<span
														role="img"
														aria-label={title}
														className={cn("inline-block size-2.5 rounded-full mt-1.5", dot[d.status] ?? dot.offline)}
													/>
												</TooltipTrigger>
												<TooltipContent>{title}</TooltipContent>
											</Tooltip>
										</td>
										<td className="min-w-48">
											<div className="font-medium">{d.name || d.model || d.vendor || d.maker || t`Unknown device`}</div>
											<div className="text-xs text-muted-foreground">
												{[d.vendor || d.maker, d.name ? d.model : "", d.firmware].filter(Boolean).join(" · ")}
											</div>
										</td>
										<td className="whitespace-nowrap">
											<a
												href={`http://${d.ip}`}
												target="_blank"
												rel="noopener noreferrer"
												className="font-mono text-xs hover:underline"
												title={t`Open the device's web page`}
												onClick={(e) => e.stopPropagation()}
											>
												{d.ip}
											</a>
											<div className="text-xs text-muted-foreground">
												{modbus ? t`unit ${d.unit}` : t`device ${d.instance}`}
												{d.mac && <span className="font-mono"> · {d.mac}</span>}
											</div>
										</td>
										<td>
											{d.readings?.length ? (
												<div className="flex flex-wrap gap-x-4 gap-y-1 max-w-xl">
													{d.readings.map((r) => (
														<span key={r.name} className="whitespace-nowrap">
															<span className="text-muted-foreground">{r.name}</span>{" "}
															<span className={cn("tabular-nums font-medium", d.status === "offline" && "opacity-60")}>
																{fmt(r.value)}
																{r.unit ? ` ${r.unit}` : ""}
															</span>
														</span>
													))}
												</div>
											) : (
												<span className="text-muted-foreground">{d.status === "offline" ? t`—` : t`No readings`}</span>
											)}
											{d.status === "offline" && d.error && (
												<div className="text-xs text-red-600 dark:text-red-400 mt-1">{d.error}</div>
											)}
										</td>
										<td className="whitespace-nowrap text-muted-foreground">{systems[d.system]?.name ?? ""}</td>
										<td className="text-end whitespace-nowrap text-muted-foreground">
											{d.last_reading ? new Date(d.last_reading).toLocaleString() : ""}
										</td>
									</tr>
								)
							})}
						</tbody>
					</table>
				</div>
			)}
			{(() => {
				const d = devices?.find((x) => x.id === openId)
				return d ? (
					<FieldDeviceSheet
						device={d}
						open={!!openId}
						setOpen={(o) => !o && setOpenId("")}
						systemName={systems[d.system]?.name ?? ""}
						onChanged={load}
						onDeleted={() => {
							setOpenId("")
							load()
						}}
						onScanStarted={async () => {
							try {
								setScan(await pb.send<ScanState>(`/api/beszel/field/${protocol}/scan`, {}))
							} catch {
								// next poll
							}
						}}
					/>
				) : null
			})()}
		</Card>
	)
}
