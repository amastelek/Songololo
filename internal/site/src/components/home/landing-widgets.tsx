import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { ArrowDownIcon, ArrowUpIcon, CircleHelpIcon, GaugeIcon, MonitorIcon, NetworkIcon, RouterIcon } from "lucide-react"
import { useStore } from "@nanostores/react"
import { useEffect, useMemo, useState } from "react"
import { VendorIcon, useVendorIcons } from "@/components/nodes/vendor-icon"
import { DeviceTypeIcon } from "@/components/snmp-table/device-type"
import { snmpStatusLabel } from "@/components/snmp-table/snmp-table-columns"
import { Songololo } from "@/components/tools/songololo"
import { Card } from "@/components/ui/card"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { pb } from "@/lib/api"
import { deviceTypeLabels, snmpDeviceType } from "@/lib/snmp"
import { $turn, holdTurn, showTurn } from "@/lib/carousel"
import { $allSystemsById } from "@/lib/stores"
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
/** each agent is at a site with an internet line of its own */
interface SlaSite {
	system: string
	name: string
	monitors: number
	hour: SlaPeriod
	day: SlaPeriod
	month: SlaPeriod
}
interface SlaResponse {
	sites: SlaSite[]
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

/** which of the sites is shown, coloured by how each is doing; click to go to one */
function SiteDots({ sites, shown }: { sites: { name: string; className: string }[]; shown: number }) {
	if (sites.length < 2) return null
	return (
		<div className="flex flex-wrap items-center gap-0.5 mt-auto pt-2 -mb-1">
			{sites.map((s, i) => (
				<Tooltip key={s.name + i}>
					<TooltipTrigger asChild>
						<button type="button" className="p-1 -my-1" aria-label={s.name} aria-current={i === shown} onClick={() => showTurn(i)}>
							<span className={cn("block h-1.5 rounded-full transition-all duration-500", i === shown ? "w-5" : "w-1.5 opacity-60", s.className)} />
						</button>
					</TooltipTrigger>
					<TooltipContent>{s.name}</TooltipContent>
				</Tooltip>
			))}
		</div>
	)
}

/** a card that shows one site at a time */
function SiteCard({ children }: { children: React.ReactNode }) {
	return (
		<Card
			className="px-4 py-3 flex-1 min-w-[16rem] basis-[20rem] flex flex-col overflow-hidden"
			onPointerEnter={() => holdTurn(true)}
			onPointerLeave={() => holdTurn(false)}
		>
			{children}
		</Card>
	)
}

const slide = "animate-in fade-in slide-in-from-right-8 duration-500"

function slaDot(sla: number | null) {
	if (sla === null) return "bg-muted-foreground"
	return sla >= 99.9 ? "bg-green-500" : sla >= 99 ? "bg-amber-500" : "bg-red-500"
}

function SlaWidget() {
	const [sla, setSla] = useState<SlaResponse | null>(null)
	useEffect(() => {
		const load = () => pb.send<SlaResponse>("/api/beszel/sla", {}).then(setSla).catch(() => {})
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [])
	const turn = useStore($turn)
	const sites = useMemo(() => [...(sla?.sites ?? [])].sort((a, b) => a.name.localeCompare(b.name)), [sla])
	if (!sites.length) return null
	const shown = turn % sites.length
	const site = sites[shown]
	return (
		<SiteCard>
			<div className="flex items-center justify-between gap-2 mb-2">
				<span className="font-semibold text-sm whitespace-nowrap">
					<Trans>Connectivity SLA</Trans>
				</span>
				<span key={site.system} className={cn("text-xs truncate", slide)}>
					<span className="font-medium">{site.name}</span>
					<span className="text-[0.65rem] text-muted-foreground">
						{" · "}
						<Trans>{site.monitors} probes</Trans>
					</span>
				</span>
			</div>
			<div
				key={`b${site.system}`}
				className={cn("flex flex-col gap-1.5", slide)}
				title={t`Last hour, 24 hours and 30 days, up to the latest completed probe`}
			>
				<SlaRow label={<Trans>Hour</Trans>} p={site.hour} />
				<SlaRow label={<Trans>Day</Trans>} p={site.day} />
				<SlaRow label={<Trans>Month</Trans>} p={site.month} />
			</div>
			<SiteDots sites={sites.map((s) => ({ name: s.name, className: slaDot(s.hour.sla) }))} shown={shown} />
		</SiteCard>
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

	const systems = useStore($allSystemsById)
	const turn = useStore($turn)
	// every agent's results oldest→newest: each is at a site with an internet line of its own
	const sites = useMemo(() => {
		const bySystem = new Map<string, SpeedtestRecord[]>()
		for (const r of rows ?? []) {
			if (r.error) continue
			const list = bySystem.get(r.system)
			if (list) list.unshift(r)
			else bySystem.set(r.system, [r])
		}
		return [...bySystem]
			.map(([system, series]) => ({ system, name: systems[system]?.name ?? "", series }))
			.sort((a, b) => a.name.localeCompare(b.name))
	}, [rows, systems])

	if (!sites.length) return null
	const shown = turn % sites.length
	const { system, name, series } = sites[shown]
	const latest = series[series.length - 1]
	const dl = series.map((r) => r.download)
	const ul = series.map((r) => r.upload)
	const ping = series.map((r) => r.ping)


	return (
		<SiteCard>
			<div className="flex items-center justify-between gap-2 mb-2">
				<span className="font-semibold text-sm whitespace-nowrap">
					<Trans>Latest speed test</Trans>
				</span>
				<span key={system} className={cn("text-xs truncate", slide)}>
					<span className="font-medium">{name}</span>
					<span className="text-[0.65rem] text-muted-foreground"> · {new Date(latest.timestamp).toLocaleDateString()}</span>
				</span>
			</div>
			<div key={`b${system}`} className={cn("flex flex-wrap items-end justify-between gap-3", slide)}>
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
						<span className="text-xl font-bold tabular-nums" style={{ color: "var(--chart-4)" }}>
							{latest.ping.toFixed(latest.ping < 10 ? 1 : 0)}
							<span className="text-xs font-normal text-muted-foreground ms-0.5">ms</span>
						</span>
					</div>
				</div>
				{dl.length > 1 && (
					<div className="flex flex-col gap-1">
						<SpeedSparkline dl={dl} ul={ul} />
						<PingSparkline ping={ping} />
					</div>
				)}
			</div>
			<SiteDots sites={sites.map((x) => ({ name: x.name, className: "bg-foreground/70" }))} shown={shown} />
		</SiteCard>
	)
}

/** the ping of the same tests, on a scale of its own */
function PingSparkline({ ping, w = 168, h = 22 }: { ping: number[]; w?: number; h?: number }) {
	const pad = 3
	const max = Math.max(...ping) || 1
	const at = ping.map((v, i) => [pad + (i / (ping.length - 1)) * (w - pad * 2), h - pad - (v / max) * (h - pad * 2)])
	const [lastX, lastY] = at[at.length - 1]
	return (
		<svg width={w} height={h} viewBox={`0 0 ${w} ${h}`} className="flex-none overflow-visible" aria-hidden>
			<polyline
				points={at.map(([x, y]) => `${x.toFixed(1)},${y.toFixed(1)}`).join(" ")}
				fill="none"
				stroke="var(--chart-4)"
				strokeWidth={1.5}
				strokeLinejoin="round"
				strokeLinecap="round"
			/>
			<circle cx={lastX} cy={lastY} r={2} fill="var(--chart-4)" />
		</svg>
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
	/** makers with the most nodes */
	top?: { vendor: string; icon: string; count: number }[]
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
	const icons = useVendorIcons()
	useEffect(() => {
		const load = () => pb.send<InventoryResponse>("/api/beszel/inventory", {}).then(setInv).catch(() => {})
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [])
	if (!inv || inv.macs === 0) return null
	// the smaller makers, and the random and unknown addresses, so it all adds up
	const others = inv.macs - (inv.top ?? []).reduce((sum, v) => sum + v.count, 0)
	return (
		<Card className="px-4 py-3 flex-1 min-w-[16rem] basis-[20rem]">
			<div className="flex items-center gap-1.5 mb-3">
				<NetworkIcon className="size-4 text-muted-foreground" />
				<span className="font-semibold text-sm">
					<Trans>Node inventory</Trans>
				</span>
			</div>
			<div className="flex flex-wrap items-start gap-x-5 gap-y-3 mb-2.5">
				<InventoryStat value={inv.macs} label={<Trans>MAC addresses</Trans>} />
				<InventoryStat value={inv.vendors} label={<Trans>vendors</Trans>} />
				<InventoryStat value={inv.withIp} label={<Trans>with an IP</Trans>} />
				<div className="flex flex-col">
					<span
						className={cn(
							"text-xl font-bold tabular-nums leading-none flex items-center gap-1",
							inv.withVulns > 0 ? "text-red-600 dark:text-red-500" : ""
						)}
					>
						<MonitorIcon className="size-4" />
						{inv.withVulns.toLocaleString()}
					</span>
					<span className="text-[0.7rem] text-muted-foreground mt-0.5">
						<Trans>Known Vulns</Trans>
					</span>
				</div>
			</div>
			{!!inv.top?.length && (
				<div className="flex flex-wrap items-center gap-x-2.5 gap-y-2 border-t pt-2.5">
					{inv.top.map((v) => (
						<span key={v.vendor} className="inline-flex items-center gap-1" title={v.vendor}>
							<VendorIcon vendor={v.vendor} code={v.icon} icons={icons} />
							<span className="text-base font-bold tabular-nums leading-tight">{v.count.toLocaleString()}</span>
						</span>
					))}
					{others > 0 && (
						<span className="inline-flex items-center gap-1" title={t`Other vendors, and random or unknown MAC addresses`}>
							{/* like the logos beside it (VendorIcon) */}
							<span className="inline-flex h-5 shrink-0 items-center rounded-[4px] bg-white px-1.5 text-xs font-bold text-neutral-700 ring-1 ring-black/5">
								<Trans>Other</Trans>
							</span>
							<span className="text-base font-bold tabular-nums leading-tight">{others.toLocaleString()}</span>
						</span>
					)}
				</div>
			)}
		</Card>
	)
}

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
			const category = deviceTypeLabels[type] ? type : "other"
			count.set(category, (count.get(category) ?? 0) + 1)
		}
		return {
			total: ns.length,
			up: ns.filter((n) => n.status === "up").length,
			notUp: ns.filter((n) => n.status !== "up").sort((a, b) => a.name.localeCompare(b.name)),
			// every category there is, the biggest first
			categories: [...count].sort((a, b) => b[1] - a[1]),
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
				<InventoryStat value={c.up} label={<Trans>up</Trans>} className={c.up === c.total ? "text-green-600 dark:text-green-500" : "text-amber-600 dark:text-amber-400"} />
				{c.notUp.length ? (
					<Tooltip>
						<TooltipTrigger asChild>
							<span className="look-around cursor-default text-2xl leading-none" role="img" aria-label={t`Not up: ${c.notUp.map((n) => n.name).join(", ")}`}>
								👀
							</span>
						</TooltipTrigger>
						<TooltipContent>
							{c.notUp.slice(0, 12).map((n, i) => (
								<div key={`${n.name}-${i}`}>
									{n.name} · {snmpStatusLabel(n.status)}
								</div>
							))}
							{c.notUp.length > 12 && <Trans>and {c.notUp.length - 12} more</Trans>}
						</TooltipContent>
					</Tooltip>
				) : (
					<Songololo />
				)}
			</div>
			<div className="flex flex-wrap items-start gap-x-4 gap-y-2 border-t pt-2.5">
				{/* the categories and icons of the status display below */}
				{c.categories.map(([type, n]) => {
					const label = deviceTypeLabels[type]?.() ?? t`Other`
					return (
						<Tooltip key={type}>
							<TooltipTrigger asChild>
								<span className="inline-flex items-center gap-1.5 cursor-default" role="img" aria-label={`${label}: ${n}`}>
									{type === "other" ? (
										<CircleHelpIcon className="size-4 text-muted-foreground" />
									) : (
										<span className="pointer-events-none">
											<DeviceTypeIcon type={type} />
										</span>
									)}
									<span className="text-lg font-bold tabular-nums leading-tight">{n}</span>
								</span>
							</TooltipTrigger>
							<TooltipContent>{label}</TooltipContent>
						</Tooltip>
					)
				})}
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
