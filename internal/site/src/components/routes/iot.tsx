import { Plural, Trans, useLingui } from "@lingui/react/macro"
import { getPagePath } from "@nanostores/router"
import { ArrowDownIcon, ArrowUpIcon, CctvIcon, KeyRoundIcon, LoaderCircleIcon, RefreshCwIcon, TriangleAlertIcon } from "lucide-react"
import { memo, type ReactNode, useCallback, useEffect, useMemo, useRef, useState } from "react"
import { DeviceWebLink } from "@/components/device-web-link"
import { FeatureGate, FeatureSwitch } from "@/components/feature-switch"
import { FooterRepoLink } from "@/components/footer-repo-link"
import { useVendorIcons, VendorIcon } from "@/components/nodes/vendor-icon"
import { $router, Link } from "@/components/router"
import { Button, buttonVariants } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { toast } from "@/components/ui/use-toast"
import { isAdmin, isReadOnlyUser, pb } from "@/lib/api"
import {
	type Camera,
	type CameraFilter,
	type CameraList,
	type CameraSort,
	type CameraStream,
	cameraGroups,
	cameraName,
	channelsDown,
	clockOff,
	driftText,
	matchCamera,
	sortCameras,
	storageBad,
} from "@/lib/cameras"
import { cn, formatBytes, secondsToUptimeString } from "@/lib/utils"

/** What the cameras on the network say about themselves (fork addition). */

const time = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })

function size(bytes: number) {
	const { value, unit } = formatBytes(bytes)
	return `${value >= 10 ? Math.round(value) : value.toFixed(1)} ${unit}`
}

function Unknown() {
	return (
		<span className="text-muted-foreground/70">
			<Trans>Unknown</Trans>
		</span>
	)
}

function Status({ c }: { c: Camera }) {
	const [dot, label] = ((): [string, ReactNode] => {
		switch (c.status) {
			case "ok":
				return ["bg-green-500", <Trans key="s">Read</Trans>]
			case "refused":
				return ["bg-amber-500", <Trans key="s">Login refused</Trans>]
			case "locked":
				return ["bg-amber-500", <Trans key="s">Login locked</Trans>]
			case "nologin":
				return ["bg-amber-500", <Trans key="s">No login</Trans>]
			case "offline":
				return ["bg-red-500", <Trans key="s">No answer</Trans>]
			case "error":
				return ["bg-red-500", <Trans key="s">Not readable</Trans>]
			case "noapi":
				return ["bg-zinc-500", <Trans key="s">Not supported</Trans>]
		}
		return ["bg-zinc-500", <Trans key="s">Waiting</Trans>]
	})()
	return (
		<span className="inline-flex items-center gap-1.5 whitespace-nowrap" title={c.error || undefined}>
			<span className={cn("size-2 rounded-full shrink-0", dot)} />
			{label}
		</span>
	)
}

function streamText(s: CameraStream) {
	return [s.width && s.height ? `${s.width}×${s.height}` : "", s.codec, s.fps ? `${s.fps} fps` : "", s.kbps ? `${s.kbps} kbps` : ""]
		.filter(Boolean)
		.join(" · ")
}

function Clock({ c }: { c: Camera }) {
	const { t } = useLingui()
	const drift = c.info?.drift
	if (drift === undefined) return <Unknown />
	const by = driftText(drift)
	const text = Math.abs(drift) <= 5 ? t`On time` : drift > 0 ? t`${by} fast` : t`${by} slow`
	const ntp = c.info?.ntp === undefined ? "" : c.info.ntp ? "NTP" : t`No NTP`
	return (
		<div className="leading-tight">
			<div className={cn(clockOff(c) && "text-amber-500")}>{text}</div>
			{ntp && <div className="text-xs text-muted-foreground">{ntp}</div>}
		</div>
	)
}

function StorageCell({ c }: { c: Camera }) {
	const list = c.info?.storage
	if (!c.info) return <Unknown />
	if (!list?.length)
		return (
			<span className="text-muted-foreground/70">
				<Trans>None</Trans>
			</span>
		)
	const total = list.reduce((n, s) => n + (s.total ?? 0), 0)
	const bad = list.filter((s) => s.bad)
	return (
		<div className="leading-tight">
			<div>{total ? size(total) : <Unknown />}</div>
			<div className={cn("text-xs", bad.length ? "text-red-500" : "text-muted-foreground")}>
				{(bad[0] ?? list[0]).status}
				{list.length > 1 && ` · ${list.length}×`}
			</div>
		</div>
	)
}

function Row({ label, children }: { label: ReactNode; children: ReactNode }) {
	return (
		<div className="flex justify-between gap-4 py-1.5 border-b border-border/50 text-sm">
			<span className="text-muted-foreground shrink-0">{label}</span>
			<span className="text-end break-all">{children || <Unknown />}</span>
		</div>
	)
}

function Heading({ children }: { children: ReactNode }) {
	return <h4 className="font-medium mt-5 mb-1">{children}</h4>
}

function CameraSheet({ camera: c, onClose, onRead }: { camera: Camera | null; onClose: () => void; onRead: () => Promise<void> }) {
	const { t } = useLingui()
	const icons = useVendorIcons()
	const [busy, setBusy] = useState(false)
	if (!c) return null
	const i = c.info

	const read = async () => {
		setBusy(true)
		try {
			await pb.send(`/api/beszel/iot/${c.id}/read`, { method: "POST", requestKey: null })
			await onRead()
		} catch (e) {
			toast({ title: t`Error`, description: (e as Error).message, variant: "destructive" })
		} finally {
			setBusy(false)
		}
	}

	return (
		<Sheet open onOpenChange={(o) => !o && onClose()}>
			<SheetContent className="overflow-y-auto w-full sm:max-w-lg">
				<SheetHeader>
					<SheetTitle className="flex items-center gap-2">
						<VendorIcon vendor={c.vendor} code={c.icon} icons={icons} />
						{cameraName(c) || c.ip}
					</SheetTitle>
					<SheetDescription>
						<DeviceWebLink host={c.ip} /> · <span className="font-mono text-xs">{c.mac}</span>
					</SheetDescription>
				</SheetHeader>
				<div className="px-4 pb-6 text-sm">
					<div className="flex items-center gap-3">
						<Status c={c} />
						{!isReadOnlyUser() && c.status !== "noapi" && (
							<Button variant="outline" size="sm" onClick={read} disabled={busy}>
								<RefreshCwIcon className={cn("size-3.5 me-1.5", busy && "animate-spin")} />
								<Trans>Read now</Trans>
							</Button>
						)}
					</div>
					{c.error && <p className="mt-2 text-amber-500">{c.error}</p>}
					{c.read > 0 && c.status !== "ok" && (
						<p className="mt-2 text-muted-foreground">
							<Trans>What it said on {new Date(c.read).toLocaleString()}:</Trans>
						</p>
					)}

					<Heading>
						<Trans>Device</Trans>
					</Heading>
					<Row label={<Trans>Name on the device</Trans>}>{i?.name}</Row>
					<Row label={<Trans>Maker</Trans>}>{c.vendor}</Row>
					<Row label={<Trans>Model</Trans>}>{i?.model}</Row>
					<Row label={<Trans>Type</Trans>}>{i?.type}</Row>
					<Row label={<Trans>Serial number</Trans>}>{i?.serial}</Row>
					<Row label={<Trans>Firmware</Trans>}>{i?.firmware && [i.firmware, i.firmwareDate].filter(Boolean).join(" · ")}</Row>
					{i?.hardware && <Row label={<Trans>Hardware</Trans>}>{i.hardware}</Row>}
					{i?.uptime ? <Row label={<Trans>Uptime</Trans>}>{secondsToUptimeString(i.uptime)}</Row> : null}
					{i?.cpu !== undefined && <Row label="CPU">{i.cpu}%</Row>}
					{i?.mem !== undefined && <Row label={<Trans>Memory</Trans>}>{i.mem}%</Row>}
					<Row label={<Trans>Clock</Trans>}>{i && <Clock c={c} />}</Row>
					{i?.ntpServer && <Row label={<Trans>Time server</Trans>}>{i.ntpServer}</Row>}

					<Heading>
						<Trans>Network</Trans>
					</Heading>
					<Row label={<Trans>Switch port</Trans>}>{c.switch && [c.switch, c.port].filter(Boolean).join(" · ")}</Row>
					<Row label={<Trans>Address</Trans>}>
						{i?.dhcp === undefined ? c.ip : `${c.ip} · ${i.dhcp ? "DHCP" : t`Fixed`}`}
					</Row>
					<Row label={<Trans>Subnet mask</Trans>}>{i?.mask}</Row>
					<Row label={<Trans>Gateway</Trans>}>{i?.gateway}</Row>
					{i && <Row label={<Trans>Read over</Trans>}>{i.https ? "HTTPS" : "HTTP"}</Row>}
					{c.login && <Row label={<Trans>Login used</Trans>}>{c.login}</Row>}

					{!!i?.streams?.length && (
						<>
							<Heading>
								<Trans>Video</Trans>
							</Heading>
							{i.streams.map((s) => (
								<Row key={`${s.channel}${s.main}${s.width}${s.codec}`} label={s.name || (s.main ? t`Main stream` : t`Sub stream`)}>
									{streamText(s)}
								</Row>
							))}
						</>
					)}
					{!!i?.storage?.length && (
						<>
							<Heading>
								<Trans>Storage</Trans>
							</Heading>
							{i.storage.map((s) => (
								<Row key={s.name} label={s.name}>
									<span className={cn(s.bad && "text-red-500")}>
										{[s.status, s.total ? t`${size(s.free ?? 0)} free of ${size(s.total)}` : ""].filter(Boolean).join(" · ")}
									</span>
								</Row>
							))}
						</>
					)}
					{!!i?.channels?.length && (
						<>
							<Heading>
								<Trans>Cameras on this recorder</Trans>
							</Heading>
							{i.channels.map((ch) => (
								<Row key={ch.id} label={`${ch.id} · ${ch.name || ch.ip}`}>
									<span className={cn(!ch.online && "text-red-500")}>
										{ch.name && ch.ip ? `${ch.ip} · ` : ""}
										{ch.online ? t`Online` : t`Offline`}
									</span>
								</Row>
							))}
						</>
					)}
					{c.checked > 0 && (
						<p className="mt-4 text-xs text-muted-foreground">
							<Trans>Last tried {new Date(c.checked).toLocaleString()}</Trans>
						</p>
					)}
				</div>
			</SheetContent>
		</Sheet>
	)
}

function CameraTable() {
	const { t } = useLingui()
	const icons = useVendorIcons()
	const [data, setData] = useState<CameraList | null>(null)
	const [error, setError] = useState("")
	const [search, setSearch] = useState("")
	const [filter, setFilter] = useState<CameraFilter>("all")
	const [sort, setSort] = useState<{ by: CameraSort; down: boolean }>({ by: "name", down: false })
	const [openId, setOpenId] = useState("")
	// a link from the home page: /iot?camera=<mac> opens that camera and marks its row
	const [linked] = useState(() => new URLSearchParams(window.location.search).get("camera") ?? "")
	const linkedRow = useRef<HTMLTableRowElement>(null)

	const load = useCallback(async () => {
		try {
			setData(await pb.send<CameraList>("/api/beszel/iot", { requestKey: null }))
			setError("")
		} catch (e) {
			setError((e as Error).message)
		}
	}, [])

	const loaded = !!data
	// biome-ignore lint/correctness/useExhaustiveDependencies: once, when the list is there
	useEffect(() => {
		const camera = linked && data?.devices.find((c) => c.mac === linked)
		if (!camera) return
		linkedRow.current?.scrollIntoView({ block: "center" })
		setOpenId(camera.id)
		// a reload shouldn't open it again
		window.history.replaceState(null, "", window.location.pathname)
	}, [loaded])

	const running = !!data?.total
	useEffect(() => {
		load()
		const timer = setInterval(load, running ? 5_000 : 30_000)
		return () => clearInterval(timer)
	}, [load, running])

	const devices = data?.devices ?? []
	const counts = useMemo(() => {
		const n: Record<CameraFilter, number> = { all: devices.length, ok: 0, problem: 0, login: 0, offline: 0, noapi: 0 }
		for (const c of devices) for (const g of cameraGroups(c)) n[g]++
		return n
	}, [devices])
	const shown = useMemo(
		() =>
			sortCameras(
				devices.filter((c) => (filter === "all" || cameraGroups(c).includes(filter)) && matchCamera(c, search)),
				sort.by,
				sort.down
			),
		[devices, filter, search, sort]
	)
	const open = devices.find((c) => c.id === openId) ?? null

	const filters: [CameraFilter, string, string][] = [
		["all", t`All`, ""],
		["ok", t`Read`, "bg-green-500"],
		["problem", t`Attention`, "bg-amber-500"],
		["login", t`Login needed`, "bg-amber-500"],
		["offline", t`No answer`, "bg-red-500"],
		["noapi", t`Not supported`, "bg-zinc-500"],
	]
	const columns: [CameraSort, string][] = [
		["name", t`Name`],
		["vendor", t`Model`],
		["status", t`Status`],
		["firmware", t`Firmware`],
		["video", t`Video`],
		["clock", t`Clock`],
		["storage", t`Storage`],
		["uptime", t`Uptime`],
		["port", t`Switch port`],
	]
	const settings = getPagePath($router, "settings", { name: "cameras" })

	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-4">
				<div className="flex flex-wrap items-end justify-between gap-3">
					<div>
						<CardTitle className="mb-2 flex items-center gap-3">
							IOT
							<FeatureSwitch name="iot" what={t`Polling`} />
						</CardTitle>
						<CardDescription>
							{running ? (
								<span className="inline-flex items-center gap-1.5">
									<LoaderCircleIcon className="size-3.5 animate-spin" />
									<Trans>
										Reading the cameras: {data?.done} of {data?.total}
									</Trans>
								</span>
							) : data?.next ? (
								<Trans>
									Every camera is read once an hour. Next at {time(data.next)}. Click on a camera to see everything it says.
								</Trans>
							) : (
								<Trans>Every camera is read when the agent starts and then once an hour.</Trans>
							)}
						</CardDescription>
					</div>
					<div className="flex items-center gap-2">
						<Input placeholder={t`Filter...`} value={search} onChange={(e) => setSearch(e.target.value)} className="w-56" />
						{isAdmin() && (
							<Link href={settings} className={cn(buttonVariants({ variant: "outline" }))}>
								<KeyRoundIcon className="size-4 me-1.5" />
								<Trans>Logins</Trans>
							</Link>
						)}
					</div>
				</div>
				{error && <p className="text-sm text-red-500 mt-2">{error}</p>}
				{!!data?.oldAgents?.length && (
					<p className="text-sm text-amber-500 mt-2">
						<Trans>
							{data.oldAgents.join(", ")}: update the agent to {data.needs} or later to read cameras.
						</Trans>
					</p>
				)}
				{data && data.logins === 0 && devices.length > 0 && (
					<p className="text-sm text-amber-500 mt-2">
						{isAdmin() ? (
							<Trans>
								No camera login is saved yet.{" "}
								<Link href={settings} className="underline underline-offset-2">
									Add one
								</Link>{" "}
								and the cameras are read straight away.
							</Trans>
						) : (
							<Trans>No camera login is saved yet. An admin can add one in the settings.</Trans>
						)}
					</p>
				)}
				{devices.length > 0 && (
					<div className="flex flex-wrap gap-1.5 mt-3">
						{filters
							.filter(([f]) => f === "all" || counts[f] > 0 || filter === f)
							.map(([f, label, dot]) => (
								<button
									key={f}
									type="button"
									aria-pressed={filter === f}
									onClick={() => setFilter(f)}
									className={cn(
										"inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs transition-colors",
										filter === f ? "bg-accent border-foreground/30" : "hover:bg-accent/50"
									)}
								>
									{dot && <span className={cn("size-2 rounded-full", dot)} />}
									{label}
									<span className="tabular-nums text-muted-foreground">{counts[f]}</span>
								</button>
							))}
					</div>
				)}
			</CardHeader>

			{!data ? (
				!error && <LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto my-16" />
			) : devices.length === 0 ? (
				<p className="text-sm text-muted-foreground px-2 py-10 text-center max-w-xl mx-auto">
					<Trans>No cameras yet. They come from the Nodes app, by the maker of their MAC address.</Trans>
				</p>
			) : (
				<div className="rounded-md border overflow-x-auto">
					<Table>
						<TableHeader>
							<TableRow>
								{columns.map(([by, label]) => (
									<TableHead
										key={by}
										className="px-3 whitespace-nowrap"
										aria-sort={sort.by === by ? (sort.down ? "descending" : "ascending") : undefined}
									>
										<button
											type="button"
											className="inline-flex items-center gap-1 hover:text-foreground"
											onClick={() => setSort((s) => ({ by, down: s.by === by && !s.down }))}
										>
											{label}
											{sort.by === by &&
												(sort.down ? <ArrowDownIcon className="size-3.5" /> : <ArrowUpIcon className="size-3.5" />)}
										</button>
									</TableHead>
								))}
							</TableRow>
						</TableHeader>
						<TableBody>
							{shown.map((c) => {
								const i = c.info
								const main = i?.streams?.find((s) => s.main) ?? i?.streams?.[0]
								const down = channelsDown(c)
								return (
									<TableRow
										key={c.id}
										ref={c.mac === linked ? linkedRow : undefined}
										className={cn("cursor-pointer text-sm", c.mac === linked && "bg-accent/60")}
										onClick={() => setOpenId(c.id)}>
										<TableCell className="px-3 py-1.5 leading-tight">
											<div className="max-w-52 truncate">{cameraName(c) || <Unknown />}</div>
											<DeviceWebLink host={c.ip} className="text-xs text-muted-foreground" />
										</TableCell>
										<TableCell className="px-3 py-1.5">
											<div className="flex items-center gap-2">
												<VendorIcon vendor={c.vendor} code={c.icon} icons={icons} />
												<div className="leading-tight whitespace-nowrap">
													{i?.model || <Unknown />}
													{!!i?.channels?.length && (
														<div className={cn("text-xs", down ? "text-red-500" : "text-muted-foreground")}>
															{down ? (
																<Trans>
																	{down} of {i.channels.length} cameras offline
																</Trans>
															) : (
																<Plural value={i.channels.length} one="# camera" other="# cameras" />
															)}
														</div>
													)}
												</div>
											</div>
										</TableCell>
										<TableCell className="px-3 py-1.5">
											<Status c={c} />
										</TableCell>
										<TableCell className="px-3 py-1.5 leading-tight whitespace-nowrap">
											{i?.firmware || <Unknown />}
											{i?.firmwareDate && <div className="text-xs text-muted-foreground">{i.firmwareDate}</div>}
										</TableCell>
										<TableCell className="px-3 py-1.5 leading-tight whitespace-nowrap">
											{main ? `${main.width}×${main.height}` : <Unknown />}
											{main && (
												<div className="text-xs text-muted-foreground">
													{[main.codec, main.fps ? `${main.fps} fps` : ""].filter(Boolean).join(" · ")}
												</div>
											)}
										</TableCell>
										<TableCell className="px-3 py-1.5 whitespace-nowrap">
											<Clock c={c} />
										</TableCell>
										<TableCell className="px-3 py-1.5 whitespace-nowrap">
											<span className="inline-flex items-center gap-1.5">
												{storageBad(c) && <TriangleAlertIcon className="size-3.5 text-red-500 shrink-0" />}
												<StorageCell c={c} />
											</span>
										</TableCell>
										<TableCell className="px-3 py-1.5 whitespace-nowrap">
											{i?.uptime ? secondsToUptimeString(i.uptime) : <Unknown />}
										</TableCell>
										<TableCell className="px-3 py-1.5 leading-tight whitespace-nowrap">
											{c.switch || <Unknown />}
											{c.port && <div className="text-xs text-muted-foreground">{c.port}</div>}
										</TableCell>
									</TableRow>
								)
							})}
							{shown.length === 0 && (
								<TableRow>
									<TableCell colSpan={columns.length} className="h-24 text-center text-muted-foreground">
										<Trans>No results.</Trans>
									</TableCell>
								</TableRow>
							)}
						</TableBody>
					</Table>
				</div>
			)}
			<CameraSheet key={openId} camera={open} onClose={() => setOpenId("")} onRead={load} />
		</Card>
	)
}

export default memo(() => {
	useEffect(() => {
		document.title = "IOT / Songololo"
	}, [])
	return (
		<>
			<FeatureGate
				name="iot"
				title={
					<span className="inline-flex items-center gap-2">
						<CctvIcon className="size-5" />
						IOT
					</span>
				}
			>
				<CameraTable />
			</FeatureGate>
			<FooterRepoLink />
		</>
	)
})
