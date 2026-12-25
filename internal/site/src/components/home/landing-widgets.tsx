import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { ArrowDownIcon, ArrowUpIcon, GaugeIcon, NetworkIcon, RouterIcon, ShieldAlertIcon } from "lucide-react"
import { useEffect, useMemo, useState } from "react"
import { Card } from "@/components/ui/card"
import { pb } from "@/lib/api"
import { snmpDeviceType } from "@/lib/snmp"
import { cn } from "@/lib/utils"
import type { SnmpNodeRecord, SpeedtestRecord } from "@/types"

/** colour of LED segment i (0 = bottom) of n: red at the bottom → green at the top */
function segColor(i: number, n: number) {
	const hue = n <= 1 ? 120 : (i / (n - 1)) * 120
	return `hsl(${hue} 85% 50%)`
}

/**
 * Winamp/LED-style equaliser: a row of columns, each split into `segments` stacked
 * cells with gaps. For each column, `frac(value)` (0–1) decides how many cells light up
 * from the bottom; lit cells carry a red→amber→green gradient (green only on tall columns),
 * unlit cells stay dim. The classic spectrum-analyser / VU-meter look.
 */
function LedBars({
	series,
	frac,
	segments = 11,
	max = 48,
	className,
}: {
	series: number[] | null
	frac: (v: number) => number
	segments?: number
	max?: number
	className?: string
}) {
	const bars = series && series.length ? series.slice(-max) : []
	if (bars.length === 0) {
		return <div className={cn("flex items-end h-9 flex-1 min-w-0", className)}><div className="flex-1 h-px bg-muted-foreground/20 self-end" /></div>
	}
	return (
		<div className={cn("flex items-end gap-px h-9 flex-1 min-w-0", className)} aria-hidden>
			{bars.map((v, bi) => {
				const lit = Math.round(Math.max(0, Math.min(1, frac(v))) * segments)
				return (
					<div key={bi} className="flex flex-col-reverse gap-px flex-1 min-w-[2px] h-full">
						{Array.from({ length: segments }, (_, si) => (
							<div
								key={si}
								className="flex-1 rounded-[2.5px]"
								style={si < lit ? { background: segColor(si, segments) } : undefined}
								data-off={si < lit ? undefined : ""}
							/>
						))}
					</div>
				)
			})}
		</div>
	)
}

interface SlaPeriod {
	sla: number | null
	loss: number | null
	total: number
	success: number
	series: number[] | null
}
interface SlaResponse {
	monitors: number
	hour: SlaPeriod
	day: SlaPeriod
	month: SlaPeriod
}

/** colour for an uptime percentage */
function slaClass(sla: number | null) {
	if (sla === null) return "text-muted-foreground"
	if (sla >= 99.9) return "text-green-600 dark:text-green-500"
	if (sla >= 99) return "text-amber-600 dark:text-amber-500"
	return "text-red-600 dark:text-red-500"
}

// show the uptime level directly: 100% fills the column, lower values are proportionally
// shorter (a gentle floor keeps a healthy-but-slightly-degraded slot from reading as empty)
const slaFrac = (v: number) => (v >= 99.5 ? 1 : v / 100)

function SlaRow({ label, p }: { label: React.ReactNode; p: SlaPeriod }) {
	return (
		<div className="flex items-center gap-3">
			<span className="w-10 shrink-0 text-[0.65rem] uppercase tracking-wide text-muted-foreground">{label}</span>
			<LedBars series={p.series} frac={slaFrac} max={48} />
			<span className={cn("w-[4.2rem] shrink-0 text-right text-base font-bold tabular-nums leading-none", slaClass(p.sla))}>
				{p.sla === null ? "—" : `${p.sla.toFixed(2)}%`}
			</span>
		</div>
	)
}

function SlaWidget() {
	const [sla, setSla] = useState<SlaResponse | null>(null)
	useEffect(() => {
		const load = () => pb.send<SlaResponse>("/api/beszel/sla", {}).then(setSla).catch(() => {})
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [])
	if (!sla || sla.monitors === 0) return null
	return (
		<Card className="px-4 py-3 flex-1 min-w-[16rem] basis-[20rem]">
			<div className="flex items-center justify-between mb-2">
				<span className="font-semibold text-sm">
					<Trans>Connectivity SLA</Trans>
				</span>
				<span className="text-[0.65rem] text-muted-foreground">
					<Trans>uptime · {sla.monitors} probes</Trans>
				</span>
			</div>
			<div className="flex flex-col gap-1.5" title={t`Last hour, 24 hours and 30 days, up to the latest completed probe`}>
				<SlaRow label={<Trans>Hour</Trans>} p={sla.hour} />
				<SlaRow label={<Trans>Day</Trans>} p={sla.day} />
				<SlaRow label={<Trans>Month</Trans>} p={sla.month} />
			</div>
		</Card>
	)
}

function mbps(v: number) {
	return v >= 100 ? v.toFixed(0) : v.toFixed(1)
}

function SpeedtestWidget() {
	const [rows, setRows] = useState<SpeedtestRecord[] | null>(null)
	useEffect(() => {
		const since = Date.now() - 30 * 86400_000
		const load = () =>
			pb
				.collection<SpeedtestRecord>("speedtest_results")
				.getFullList({ filter: pb.filter("timestamp > {:s}", { s: since }), sort: "-timestamp", requestKey: "st-widget" })
				.then(setRows)
				.catch((e) => {
					if (!(e as { isAbort?: boolean })?.isAbort) setRows([])
				})
		load()
		let unsub: (() => void) | undefined
		pb.collection("speedtest_results").subscribe("*", load).then((u) => {
			unsub = u
		})
		return () => unsub?.()
	}, [])

	const latest = useMemo(() => (rows ?? []).find((r) => !r.error), [rows])
	// this system's results oldest→newest, for the sparkline
	const series = useMemo(() => {
		if (!latest) return [] as SpeedtestRecord[]
		return [...(rows ?? [])].filter((r) => r.system === latest.system && !r.error).reverse()
	}, [rows, latest])
	const dl = useMemo(() => series.map((r) => r.download), [series])
	const ul = useMemo(() => series.map((r) => r.upload), [series])

	if (!rows || !latest) return null

	return (
		<Card className="px-4 py-3 flex-1 min-w-[16rem] basis-[20rem]">
			<div className="flex items-center justify-between mb-2">
				<span className="font-semibold text-sm">
					<Trans>Latest speed test</Trans>
				</span>
				<span className="text-[0.65rem] text-muted-foreground">{new Date(latest.timestamp).toLocaleDateString()}</span>
			</div>
			<div className="flex flex-wrap items-end justify-between gap-3">
				<div className="flex gap-4">
					<div className="flex flex-col">
						<span className="text-[0.7rem] text-muted-foreground flex items-center gap-0.5">
							<ArrowDownIcon className="size-3" />
							<Trans>Down</Trans>
						</span>
						<span className="text-xl font-bold tabular-nums" style={{ color: "var(--chart-1)" }}>
							{mbps(latest.download)}
							<span className="text-xs font-normal text-muted-foreground ms-0.5">Mbps</span>
						</span>
					</div>
					<div className="flex flex-col">
						<span className="text-[0.7rem] text-muted-foreground flex items-center gap-0.5">
							<ArrowUpIcon className="size-3" />
							<Trans>Up</Trans>
						</span>
						<span className="text-xl font-bold tabular-nums" style={{ color: "var(--chart-2)" }}>
							{mbps(latest.upload)}
							<span className="text-xs font-normal text-muted-foreground ms-0.5">Mbps</span>
						</span>
					</div>
					<div className="flex flex-col">
						<span className="text-[0.7rem] text-muted-foreground flex items-center gap-0.5">
							<GaugeIcon className="size-3" />
							<Trans>Ping</Trans>
						</span>
						<span className="text-xl font-bold tabular-nums">
							{latest.ping.toFixed(0)}
							<span className="text-xs font-normal text-muted-foreground ms-0.5">ms</span>
						</span>
					</div>
				</div>
				{dl.length > 1 && <SpeedSparkline dl={dl} ul={ul} />}
			</div>
		</Card>
	)
}

/** a small two-line sparkline (download blue, upload green) over the last 30 days */
function SpeedSparkline({ dl, ul, w = 168, h = 40 }: { dl: number[]; ul: number[]; w?: number; h?: number }) {
	const pad = 3
	const max = Math.max(1, ...dl, ...ul)
	const pts = (s: number[]) =>
		s
			.map((v, i) => {
				const x = s.length === 1 ? w / 2 : (i / (s.length - 1)) * (w - pad * 2) + pad
				const y = h - pad - (v / max) * (h - pad * 2)
				return `${x.toFixed(1)},${y.toFixed(1)}`
			})
			.join(" ")
	const lastX = dl.length === 1 ? w / 2 : (w - pad * 2) + pad
	const lastY = h - pad - (dl[dl.length - 1] / max) * (h - pad * 2)
	return (
		<svg width={w} height={h} viewBox={`0 0 ${w} ${h}`} className="flex-none overflow-visible" aria-hidden>
			{ul.length > 1 && (
				<polyline
					points={pts(ul)}
					fill="none"
					stroke="var(--chart-2)"
					strokeWidth={1.5}
					strokeOpacity={0.8}
					strokeLinejoin="round"
					strokeLinecap="round"
				/>
			)}
			<polyline
				points={pts(dl)}
				fill="none"
				stroke="var(--chart-1)"
				strokeWidth={1.75}
				strokeLinejoin="round"
				strokeLinecap="round"
			/>
			<circle cx={lastX} cy={lastY} r={2.2} fill="var(--chart-1)" />
		</svg>
	)
}

interface InventoryResponse {
	macs: number
	vendors: number
	withIp: number
	withVulns: number
}

function InventoryStat({ value, label, className }: { value: number; label: React.ReactNode; className?: string }) {
	return (
		<div className="flex flex-col">
			<span className={cn("text-xl font-bold tabular-nums leading-none", className)}>{value.toLocaleString()}</span>
			<span className="text-[0.7rem] text-muted-foreground mt-0.5">{label}</span>
		</div>
	)
}

/** Node-inventory roll-up: MACs, vendors, addressed hosts and vulnerable hosts (fork addition). */
function InventoryWidget() {
	const [inv, setInv] = useState<InventoryResponse | null>(null)
	useEffect(() => {
		const load = () => pb.send<InventoryResponse>("/api/beszel/inventory", {}).then(setInv).catch(() => {})
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [])
	if (!inv || inv.macs === 0) return null
	return (
		<Card className="px-4 py-3 flex-1 min-w-[16rem] basis-[20rem]">
			<div className="flex items-center gap-1.5 mb-3">
				<NetworkIcon className="size-4 text-muted-foreground" />
				<span className="font-semibold text-sm">
					<Trans>Node inventory</Trans>
				</span>
			</div>
			<div className="flex flex-wrap items-start gap-x-6 gap-y-3">
				<InventoryStat value={inv.macs} label={<Trans>MAC addresses</Trans>} />
				<InventoryStat value={inv.vendors} label={<Trans>vendors</Trans>} />
				<InventoryStat value={inv.withIp} label={<Trans>with an IP address</Trans>} />
				<div className="flex flex-col">
					<span
						className={cn(
							"text-xl font-bold tabular-nums leading-none flex items-center gap-1",
							inv.withVulns > 0 ? "text-red-600 dark:text-red-500" : ""
						)}
					>
						{inv.withVulns > 0 && <ShieldAlertIcon className="size-4" />}
						{inv.withVulns.toLocaleString()}
					</span>
					<span className="text-[0.7rem] text-muted-foreground mt-0.5">
						<Trans>with known vulnerabilities</Trans>
					</span>
				</div>
			</div>
		</Card>
	)
}

function SmallStat({ value, label, className }: { value: number; label: React.ReactNode; className?: string }) {
	return (
		<div className="flex flex-col">
			<span className={cn("text-lg font-bold tabular-nums leading-none", className)}>{value.toLocaleString()}</span>
			<span className="text-[0.7rem] text-muted-foreground mt-0.5">{label}</span>
		</div>
	)
}

const SNMP_CATEGORIES: { id: string; types: string[]; label: () => string }[] = [
	{ id: "ap", types: ["ap"], label: () => t`APs` },
	{ id: "router", types: ["router"], label: () => t`routers` },
	{ id: "firewall", types: ["firewall"], label: () => t`firewalls` },
	{ id: "switch", types: ["switch"], label: () => t`switches` },
	{ id: "power", types: ["pdu", "power", "meter", "ups"], label: () => t`power` },
	{ id: "cooling", types: ["cooling", "sensor"], label: () => t`cooling & env` },
	{ id: "gateway", types: ["gateway"], label: () => t`gateways` },
	{ id: "printer", types: ["printer"], label: () => t`printers` },
	{ id: "camera", types: ["camera"], label: () => t`cameras` },
	{ id: "storage", types: ["storage"], label: () => t`storage` },
	{ id: "server", types: ["server"], label: () => t`servers` },
	{ id: "plc", types: ["plc"], label: () => t`PLCs` },
	{ id: "other", types: [], label: () => t`other` },
]

/** SNMP-device roll-up: total, how many are up, and a breakdown by category (fork addition). */
function SnmpWidget() {
	const [nodes, setNodes] = useState<SnmpNodeRecord[] | null>(null)
	useEffect(() => {
		const load = () =>
			pb
				.collection<SnmpNodeRecord>("snmp_nodes")
				.getFullList({ fields: "status,devType,profiles,vendor,model,sysDescr,name", requestKey: "snmp-widget" })
				.then(setNodes)
				.catch((e) => {
					if (!(e as { isAbort?: boolean })?.isAbort) setNodes([])
				})
		load()
		// the hub replaces these records in bulk, which sends no realtime events
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [])

	const c = useMemo(() => {
		const ns = nodes ?? []
		const count = new Map<string, number>()
		for (const n of ns) {
			const type = snmpDeviceType(n)
			const category = SNMP_CATEGORIES.find((x) => x.types.includes(type))?.id ?? "other"
			count.set(category, (count.get(category) ?? 0) + 1)
		}
		return {
			total: ns.length,
			up: ns.filter((n) => n.status === "up").length,
			// every category there is, the biggest first
			categories: SNMP_CATEGORIES.map((x) => ({ ...x, n: count.get(x.id) ?? 0 }))
				.filter((x) => x.n > 0)
				.sort((a, b) => b.n - a.n),
		}
	}, [nodes])

	if (!nodes || c.total === 0) return null
	return (
		<Card className="px-4 py-3 flex-1 min-w-[16rem] basis-[22rem]">
			<div className="flex items-center gap-1.5 mb-3">
				<RouterIcon className="size-4 text-muted-foreground" />
				<span className="font-semibold text-sm">
					<Trans>SNMP devices</Trans>
				</span>
			</div>
			<div className="flex items-center gap-x-6 gap-y-3 mb-2.5">
				<InventoryStat value={c.total} label={<Trans>devices</Trans>} />
				<InventoryStat value={c.up} label={<Trans>up</Trans>} className={c.up === c.total ? "text-green-600 dark:text-green-500" : ""} />
			</div>
			<div className="flex flex-wrap items-start gap-x-4 gap-y-2 border-t pt-2.5">
				{c.categories.map((x) => (
					<SmallStat key={x.id} value={x.n} label={x.label()} />
				))}
			</div>
		</Card>
	)
}

/** Connectivity-SLA, speed-test, node-inventory and SNMP-device widgets above the systems table (fork addition). */
export function LandingWidgets() {
	return (
		<div className="flex flex-wrap gap-4 mb-4 empty:hidden">
			<SlaWidget />
			<SpeedtestWidget />
			<InventoryWidget />
			<SnmpWidget />
		</div>
	)
}
