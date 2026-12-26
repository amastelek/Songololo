import { Trans, useLingui } from "@lingui/react/macro"
import { LoaderCircleIcon, PencilIcon, RouteIcon, Trash2Icon } from "lucide-react"
import { type ReactNode, type RefObject, useEffect, useMemo, useState } from "react"
import { CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts"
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
import { DeviceWebLink } from "@/components/device-web-link"
import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { useToast } from "@/components/ui/use-toast"
import { isReadOnlyUser, pb } from "@/lib/api"
import {
	formatBps,
	formatKwh,
	formatValue,
	formatWatts,
	projectKwh,
	sensorStatusClass,
	snmpKind,
	deviceTypeLabels,
	snmpDeviceType,
	ymonth,
	ymonthLabel,
} from "@/lib/snmp"
import { deviceSample, recordTime } from "@/lib/snmp-history"
import { $allSystemsById } from "@/lib/stores"
import { cn, secondsToUptimeString } from "@/lib/utils"
import { useStandIn } from "@/lib/pollers"
import type { SnmpDeviceRecord, SnmpEnergyRecord, SnmpNodeRecord, SnmpStatsRecord } from "@/types"
import { SnmpDeviceDialog } from "./device-dialog"
import { PortSections } from "./node-ports"
import { RoutesDialog } from "./routes-dialog"
import { SnmpStatusBadge } from "./snmp-table-columns"

const categoryLabels: Record<string, string> = {
	power: "Power",
	cooling: "Cooling",
	health: "Health",
	wireless: "Wireless",
	printer: "Printer",
}

const ranges = {
	"1h": { type: "1m", ms: 3600e3 },
	"12h": { type: "10m", ms: 12 * 3600e3 },
	"24h": { type: "20m", ms: 24 * 3600e3 },
	"1w": { type: "120m", ms: 7 * 24 * 3600e3 },
	"30d": { type: "480m", ms: 30 * 24 * 3600e3 },
} as const
type RangeKey = keyof typeof ranges

export function SnmpNodeSheet({
	sheetOpen,
	setSheetOpen,
	activeNode,
	onChanged,
}: {
	sheetOpen: boolean
	setSheetOpen: (open: boolean) => void
	activeNode: RefObject<SnmpNodeRecord | null>
	onChanged?: () => void
}) {
	const { t } = useLingui()
	const { toast } = useToast()
	const base = activeNode.current
	const [node, setNode] = useState<SnmpNodeRecord | null>(null)
	const standInId = useStandIn(base?.system ?? "")
	const [energy, setEnergy] = useState<SnmpEnergyRecord[]>([])
	const [upstream, setUpstream] = useState<Upstream[] | null>(null)
	const [device, setDevice] = useState<SnmpDeviceRecord | null>(null)
	const [editOpen, setEditOpen] = useState(false)
	const [deleteOpen, setDeleteOpen] = useState(false)
	const [routesOpen, setRoutesOpen] = useState(false)
	const [loading, setLoading] = useState(false)

	useEffect(() => {
		if (!sheetOpen || !base) return
		setNode(base)
		setEnergy([])
		setUpstream(null)
		let left = false
		setDevice(null)
		setLoading(true)
		const opts = { requestKey: null }
		// apart, so it doesn't hold up the rest
		pb.send<Upstream[]>(`/api/beszel/snmp/device/${base.device}/upstream`, opts)
			.then((u) => !left && setUpstream(u))
			.catch(() => {})
		Promise.all([
			pb.collection<SnmpNodeRecord>("snmp_nodes").getOne(base.id, opts).then(setNode),
			pb
				.collection<SnmpEnergyRecord>("snmp_energy")
				.getFullList({ ...opts, filter: pb.filter("device={:d}", { d: base.device }), sort: "-ymonth,meter" })
				.then(setEnergy),
			isReadOnlyUser()
				? Promise.resolve()
				: pb
						.collection<SnmpDeviceRecord>("snmp_devices")
						.getOne(base.device, opts)
						.then(setDevice)
						.catch(() => {}),
		])
			.catch((e) => {
				if (!e?.isAbort) console.error(e)
			})
			.finally(() => setLoading(false))
		return () => {
			left = true
		}
	}, [sheetOpen, base?.id])

	async function remove() {
		if (!node) return
		try {
			await pb.collection("snmp_devices").delete(node.device)
			toast({ title: t`Device deleted` })
			setSheetOpen(false)
			onChanged?.()
		} catch (e) {
			toast({ title: t`Failed to delete device`, description: (e as Error)?.message, variant: "destructive" })
		}
	}

	const n = node ?? base
	if (!n) return null
	const system = $allSystemsById.get()[n.system]
	const standIn = standInId ? $allSystemsById.get()[standInId]?.name : ""
	const s = n.summary ?? {}

	const reported = device?.reported || t`Not defined`
	return (
		<Sheet open={sheetOpen} onOpenChange={setSheetOpen}>
			<SheetContent className="w-full sm:max-w-3xl overflow-y-auto p-4 sm:p-6">
				<SheetHeader className="p-0">
					<SheetTitle className="flex items-center gap-2 flex-wrap pe-6">
						{n.name}
						<SnmpStatusBadge status={n.status} polled={n.polled} />
						{loading && <LoaderCircleIcon className="animate-spin size-4 opacity-60" />}
					</SheetTitle>
					<SheetDescription>
						<DeviceWebLink host={n.host} />
						{[
							deviceTypeLabels[snmpDeviceType(n)]?.(),
							snmpKind(n),
							n.model,
							system ? (standIn ? t`polled by ${standIn} while ${system.name} is down` : t`polled by ${system.name}`) : "",
						]
							.filter(Boolean)
							.map((x) => ` · ${x}`)
							.join("")}
					</SheetDescription>
				</SheetHeader>

				{device && (
					<div className="flex gap-2 mt-1">
						<Button variant="outline" size="sm" onClick={() => setEditOpen(true)}>
							<PencilIcon className="size-4 me-1.5" />
							<Trans>Edit</Trans>
						</Button>
						<Button variant="outline" size="sm" onClick={() => setDeleteOpen(true)}>
							<Trash2Icon className="size-4 me-1.5" />
							<Trans>Delete</Trans>
						</Button>
						{["router", "firewall"].includes(snmpDeviceType(n)) && (
							<>
								<Button variant="outline" size="sm" onClick={() => setRoutesOpen(true)}>
									<RouteIcon className="size-4 me-1.5" />
									<Trans>Routes</Trans>
								</Button>
								<RoutesDialog device={n.device} name={n.name} open={routesOpen} setOpen={setRoutesOpen} />
							</>
						)}
					</div>
				)}

				{n.error && <div className="text-sm text-destructive break-all mt-2">{n.error}</div>}

				<Section title={t`Overview`}>
					<KV
						rows={[
							["sysName", n.sysName],
							["sysDescr", n.sysDescr],
							[t`Vendor`, n.vendor],
							[t`Location`, device?.location && n.location ? `${n.location} (${t`overridden, the device reports: ${reported}`})` : n.location],
							[t`Contact`, n.contact],
							[
								["switch", "router", "firewall", "gateway"].includes(snmpDeviceType(n)) ? t`Connected to` : t`Upstream switch`,
								upstream && <UpstreamList list={upstream} />,
							],
							[t`Uptime`, n.uptime ? secondsToUptimeString(n.uptime) : ""],
							["CPU", s.cpu !== undefined ? `${formatValue(s.cpu)} %` : ""],
							[t`Memory`, s.mem !== undefined ? `${formatValue(s.mem)} %` : ""],
							[t`Temperature`, s.temp !== undefined ? `${formatValue(s.temp)} °C` : ""],
							[t`Power`, s.power !== undefined ? formatWatts(s.power) : ""],
							[t`Energy counter`, s.energy !== undefined ? formatKwh(s.energy) : ""],
							["PoE", s.poeBudget ? `${formatWatts(s.poeUsed ?? 0)} / ${formatWatts(s.poeBudget)}` : ""],
							[t`Clients`, s.clients !== undefined ? String(s.clients) : ""],
							[t`Lowest supply`, lowestSupply(n)],
							[t`Ports up`, n.ifTotal ? `${n.ifUp} / ${n.ifTotal}` : ""],
							[t`Traffic`, n.ifTotal ? `↓ ${formatBps(n.netIn)}  ↑ ${formatBps(n.netOut)}` : ""],
							["sysObjectID", n.sysObjectId],
							[t`Detected`, n.profiles],
							[t`Poll time`, n.pollMs ? `${n.pollMs} ms` : ""],
							[t`Last poll`, n.polled ? new Date(n.polled).toLocaleString() : ""],
						]}
					/>
				</Section>

				<SupplySection node={n} cat="supplies" title={t`Toner and supplies`} />
				<SupplySection node={n} cat="paper" title={t`Paper trays`} />

				<HistoryChart node={n} open={sheetOpen} />

				{energy.length > 0 && (
					<Section title={t`Energy by month`}>
						<EnergyTable energy={energy} />
					</Section>
				)}

				{!!n.meters?.length && (
					<Section title={t`Meters`}>
						<SimpleTable
							head={[t`Meter`, t`Power`, t`Counter`]}
							rows={n.meters.map((m) => [m.n, formatWatts(m.w), m.k !== undefined ? formatKwh(m.k, 2) : "-"])}
						/>
					</Section>
				)}

				<MetricSections node={n} />

				<PortSections node={n} open={sheetOpen} />

				{device && (
					<SnmpDeviceDialog
						open={editOpen}
						setOpen={setEditOpen}
						device={device}
						onSaved={() => {
							onChanged?.()
							setSheetOpen(false)
						}}
					/>
				)}
				<AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
					<AlertDialogContent>
						<AlertDialogHeader>
							<AlertDialogTitle>
								<Trans>Delete {n.name}?</Trans>
							</AlertDialogTitle>
							<AlertDialogDescription>
								<Trans>The agent stops polling it. Its energy history stays in the Energy report.</Trans>
							</AlertDialogDescription>
						</AlertDialogHeader>
						<AlertDialogFooter>
							<AlertDialogCancel>
								<Trans>Cancel</Trans>
							</AlertDialogCancel>
							<AlertDialogAction onClick={remove}>
								<Trans>Delete</Trans>
							</AlertDialogAction>
						</AlertDialogFooter>
					</AlertDialogContent>
				</AlertDialog>
			</SheetContent>
		</Sheet>
	)
}

function Section({ title, children }: { title: string; children: ReactNode }) {
	return (
		<div className="mt-5">
			<h3 className="font-medium mb-2">{title}</h3>
			<Separator className="mb-2" />
			{children}
		</div>
	)
}

/** a switch or router that the device is connected to (internal/hub/neighbours.go) */
interface Upstream {
	name: string
	host?: string
	port?: string
	ownPort?: string
	how: "lldp" | "cdp" | "mac"
	near?: boolean
}

function UpstreamList({ list }: { list: Upstream[] }) {
	const { t } = useLingui()
	const max = 8
	if (!list.length) {
		return (
			<>
				<Trans>Unknown</Trans>
				<span className="text-muted-foreground">
					{" "}
					· <Trans>none of the polled switches shows it on a port</Trans>
				</span>
			</>
		)
	}
	return (
		<>
			{list.slice(0, max).map((u, i) => (
				<div key={i}>
					<span className="font-medium" title={u.host}>
						{u.name}
					</span>
					{u.port && ` · ${u.port}`}
					<span className="text-muted-foreground">
						{u.ownPort && ` · ${t`from ${u.ownPort}`}`}
						{" · "}
						{u.how === "mac" ? t`by its MAC address` : u.how.toUpperCase()}
						{u.near && ` · ${t`maybe through another device`}`}
					</span>
				</div>
			))}
			{list.length > max && <div className="text-muted-foreground">{t`and ${list.length - max} more`}</div>}
		</>
	)
}

function KV({ rows }: { rows: [string, ReactNode][] }) {
	const shown = rows.filter(([, v]) => v)
	return (
		<div className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
			{shown.map(([k, v]) => (
				<div key={k} className="contents">
					<span className="text-muted-foreground">{k}</span>
					<span className="break-words">{v}</span>
				</div>
			))}
		</div>
	)
}

function SimpleTable({ head, rows }: { head: ReactNode[]; rows: ReactNode[][] }) {
	return (
		<div className="overflow-x-auto border rounded-md">
			<table className="w-full text-sm">
				<thead>
					<tr className="border-b text-left">
						{head.map((h, i) => (
							<th key={i} className="px-2 py-1.5 font-medium text-muted-foreground">
								{h}
							</th>
						))}
					</tr>
				</thead>
				<tbody>
					{rows.map((r, i) => (
						<tr key={i} className="border-b last:border-0">
							{r.map((c, j) => (
								<td key={j} className="px-2 py-1 whitespace-nowrap">
									{c}
								</td>
							))}
						</tr>
					))}
				</tbody>
			</table>
		</div>
	)
}

/** Readings grouped by category (printer, power, cooling, health, wireless) */
function MetricSections({ node }: { node: SnmpNodeRecord }) {
	const groups = useMemo(() => {
		const map = new Map<string, NonNullable<SnmpNodeRecord["metrics"]>>()
		for (const m of node.metrics ?? []) {
			if (m.c === "supplies" || m.c === "paper") continue // shown as SupplySection
			const list = map.get(m.c) ?? []
			list.push(m)
			map.set(m.c, list)
		}
		const order = ["printer", "power", "cooling", "health", "wireless"]
		return [...map.entries()].sort((a, b) => order.indexOf(a[0]) - order.indexOf(b[0]))
	}, [node.metrics])

	return (
		<>
			{groups.map(([cat, metrics]) => (
				<Section key={cat} title={categoryLabels[cat] ?? cat}>
					<div className="grid sm:grid-cols-2 gap-x-6 gap-y-1 text-sm">
						{metrics.map((m) => (
							<div key={m.k} className="flex justify-between gap-3 border-b border-dashed py-0.5">
								<span className="text-muted-foreground truncate" title={m.k}>
									{m.l}
								</span>
								<span className="text-nowrap">
									{m.t || formatValue(m.v, m.u)}
									{m.s && !(m.t && m.s === "Normal") && <span className={cn("ms-1.5 text-xs", sensorStatusClass(m.s))}>{m.s}</span>}
								</span>
							</div>
						))}
					</div>
				</Section>
			))}
		</>
	)
}

function lowestSupply(n: SnmpNodeRecord): string {
	const m = n.metrics?.find((m) => m.k === "pr.lowest")
	if (m?.v === undefined) return ""
	const name = n.metrics
		?.filter((x) => x.c === "supplies" && x.v === m.v)
		.map((x) => x.l)
		.join(", ")
	return `${Math.round(m.v)} %${name ? ` (${name})` : ""}`
}

const colorantSwatch: Record<string, string> = {
	// black toner drawn in the text colour so it shows on light and dark themes
	black: "var(--foreground)",
	"photo black": "var(--foreground)",
	"matte black": "var(--foreground)",
	cyan: "#00a3e0",
	"light cyan": "#7fd3f2",
	magenta: "#e0007a",
	"light magenta": "#f28cc3",
	yellow: "#f5d100",
	red: "#d7263d",
	blue: "#2456d6",
	green: "#2e9e44",
	gray: "#8c8c8c",
	grey: "#8c8c8c",
}

/** Printer consumables or paper trays: a level bar per item. Metric text is "colour|kind|detail". */
function SupplySection({ node, cat, title }: { node: SnmpNodeRecord; cat: string; title: string }) {
	const items = (node.metrics ?? []).filter((m) => m.c === cat)
	if (!items.length) return null
	return (
		<Section title={title}>
			<div className="grid gap-2.5 text-sm">
				{items.map((m) => {
					const [colour = "", kind = "", detail = ""] = (m.t ?? "").split("|")
					const pct = m.v
					const waste = kind.includes("space left")
					const swatch = colorantSwatch[colour]
					const low = pct !== undefined && !waste && cat === "supplies" && pct <= 10
					const warn = pct !== undefined && !waste && cat === "supplies" && pct <= 25
					const empty = pct === 0 && cat === "paper"
					const bar = swatch ?? (low ? "#dc2626" : warn ? "#d97706" : "var(--primary)")
					return (
						<div key={m.k}>
							<div className="flex justify-between gap-3">
								<span className="flex items-center gap-2 min-w-0">
									{swatch && (
										<span className="size-3 rounded-full shrink-0 border" style={{ background: swatch }} />
									)}
									<span className="truncate" title={m.l}>
										{m.l}
									</span>
									{kind && <span className="text-muted-foreground text-xs shrink-0">{kind}</span>}
								</span>
								<span
									className={
										"text-nowrap tabular-nums " +
										(low || empty ? "text-red-600 dark:text-red-500 font-medium" : warn ? "text-amber-600 font-medium" : "")
									}
								>
									{pct !== undefined ? `${Math.round(pct)} %` : detail}
								</span>
							</div>
							<div className="h-2 mt-1 rounded-full bg-muted overflow-hidden">
								{pct !== undefined ? (
									<div className="h-full rounded-full" style={{ width: `${Math.max(pct, 1)}%`, background: bar }} />
								) : (
									// level not reported: hatched, so it doesn't read as full
									<div
										className="h-full w-full opacity-30"
										style={{ background: `repeating-linear-gradient(45deg, ${bar} 0 5px, transparent 5px 10px)` }}
									/>
								)}
							</div>
							{pct !== undefined && detail && !detail.endsWith("%") && (
								<div className="text-xs text-muted-foreground mt-0.5">{detail}</div>
							)}
						</div>
					)
				})}
			</div>
		</Section>
	)
}

function EnergyTable({ energy }: { energy: SnmpEnergyRecord[] }) {
	const { t } = useLingui()
	const cur = ymonth()
	return (
		<SimpleTable
			head={[t`Month`, t`Meter`, "kWh", t`Peak`, t`Average`, t`Projected`]}
			rows={energy.slice(0, 36).map((e) => {
				const proj = e.ymonth === cur ? projectKwh(e.kwh, e.ymonth, e.firstts, e.lastts) : null
				return [
					ymonthLabel(e.ymonth) + (e.ymonth === cur ? " *" : ""),
					e.meter,
					formatKwh(e.kwh, 2),
					e.peakw ? formatWatts(e.peakw) : "-",
					e.samples ? formatWatts(e.wsum / e.samples) : "-",
					proj !== null ? formatKwh(proj) : "",
				]
			})}
		/>
	)
}

/** Power, temperature, CPU history from snmp_stats */
function HistoryChart({ node, open }: { node: SnmpNodeRecord; open: boolean }) {
	const { t } = useLingui()
	const [range, setRange] = useState<RangeKey>("24h")
	const [points, setPoints] = useState<{ t: number; p?: number; tmp?: number; c?: number; m?: number }[]>([])

	useEffect(() => {
		if (!open) return
		const { type, ms } = ranges[range]
		const since = new Date(Date.now() - ms).toISOString().replace("T", " ")
		pb.collection<SnmpStatsRecord>("snmp_stats")
			.getFullList({
				filter: pb.filter("system={:s} && type={:type} && created>={:since}", { s: node.system, type, since }),
				fields: "stats,created",
				sort: "created",
				requestKey: `snmp-stats-${node.id}`,
			})
			.then((records) => {
				const pts = []
				for (const r of records) {
					const st = deviceSample(r, node)
					if (!st) continue
					pts.push({ t: recordTime(r), p: st.p, tmp: st.t, c: st.c, m: st.m })
				}
				setPoints(pts)
			})
			.catch((e) => {
				if (!e?.isAbort) console.error(e)
			})
	}, [open, node.id, range])

	const has = (k: "p" | "tmp" | "c" | "m") => points.some((p) => p[k] !== undefined && p[k] !== null)
	const series = [
		{ key: "p", label: t`Power (W)`, color: "var(--chart-1)" },
		{ key: "tmp", label: t`Temperature (°C)`, color: "var(--chart-2)" },
		{ key: "c", label: "CPU %", color: "var(--chart-3)" },
		{ key: "m", label: t`Memory %`, color: "var(--chart-4)" },
	].filter((s) => has(s.key as any))

	const fmtTime = (ts: number) =>
		range === "1w" || range === "30d"
			? new Date(ts).toLocaleDateString(undefined, { month: "short", day: "numeric" })
			: new Date(ts).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })

	return (
		<div className="mt-5">
			<div className="flex items-center justify-between mb-2">
				<h3 className="font-medium">
					<Trans>History</Trans>
				</h3>
				<Select value={range} onValueChange={(v) => setRange(v as RangeKey)}>
					<SelectTrigger className="w-28 h-8">
						<SelectValue />
					</SelectTrigger>
					<SelectContent>
						{Object.keys(ranges).map((r) => (
							<SelectItem key={r} value={r}>
								{r}
							</SelectItem>
						))}
					</SelectContent>
				</Select>
			</div>
			<Separator className="mb-2" />
			{points.length < 2 || !series.length ? (
				<p className="text-sm text-muted-foreground">
					<Trans>Not enough history yet for this range.</Trans>
				</p>
			) : (
				series.map((s) => (
					<div key={s.key} className="h-36 mb-3">
						<div className="text-xs text-muted-foreground mb-1">{s.label}</div>
						<ResponsiveContainer width="100%" height="85%">
							<LineChart data={points} margin={{ top: 4, right: 8, left: 0, bottom: 0 }}>
								<CartesianGrid vertical={false} strokeOpacity={0.3} />
								<XAxis dataKey="t" type="number" domain={["dataMin", "dataMax"]} tickFormatter={fmtTime} fontSize={11} minTickGap={40} />
								<YAxis width={44} fontSize={11} tickFormatter={(v) => formatValue(v)} />
								<Tooltip
									labelFormatter={(v) => new Date(v as number).toLocaleString()}
									formatter={(v) => [formatValue(v as number), s.label]}
									contentStyle={{ fontSize: 12, background: "var(--popover)", borderColor: "var(--border)", borderRadius: 6 }}
									labelStyle={{ color: "var(--popover-foreground)" }}
								/>
								<Line dataKey={s.key} stroke={s.color} dot={false} isAnimationActive={false} connectNulls />
							</LineChart>
						</ResponsiveContainer>
					</div>
				))
			)}
		</div>
	)
}
