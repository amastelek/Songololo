import { Trans } from "@lingui/react/macro"
import { ArrowDownIcon, ArrowUpIcon, GaugeIcon } from "lucide-react"
import { useEffect, useMemo, useState } from "react"
import { Area, AreaChart, ResponsiveContainer } from "recharts"
import { Card } from "@/components/ui/card"
import { pb } from "@/lib/api"
import { cn } from "@/lib/utils"
import type { SpeedtestRecord } from "@/types"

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

/**
 * Winamp-style equaliser: a row of coloured bars, one per rollup bucket, height ∝ uptime.
 * Each bar is a vertical green→yellow→red gradient clipped to its height, with a bright
 * peak cap — the classic spectrum-analyser look. Bars with low uptime stay short and
 * expose the red/amber top, so outages punch visible gaps in an otherwise full-height wall.
 */
function Equaliser({ series }: { series: number[] | null }) {
	// pad short series with leading blanks so the bars stay right-aligned and thin
	const bars = series && series.length ? series.slice(-48) : []
	return (
		<div className="flex items-end gap-px h-9 flex-1 min-w-0" aria-hidden>
			{bars.length === 0 ? (
				<div className="flex-1 h-px bg-muted-foreground/20 self-end" />
			) : (
				bars.map((v, i) => {
					// map uptime to a visible height: full at 100%, a short stub at/under 90%
					const h = Math.max(6, Math.min(100, (v - 90) * 10))
					return (
						<div key={i} className="relative flex-1 min-w-[2px] h-full flex items-end">
							<div
								className="w-full rounded-[1px] eq-bar"
								style={{ height: `${h}%` }}
							/>
							{/* peak cap */}
							<div
								className="absolute left-0 right-0 h-[2px] rounded-full eq-peak"
								style={{ bottom: `calc(${h}% - 1px)` }}
							/>
						</div>
					)
				})
			)}
		</div>
	)
}

function SlaRow({ label, p }: { label: React.ReactNode; p: SlaPeriod }) {
	return (
		<div className="flex items-center gap-3">
			<span className="w-10 shrink-0 text-[0.65rem] uppercase tracking-wide text-muted-foreground">{label}</span>
			<Equaliser series={p.series} />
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
			<div className="flex flex-col gap-1.5">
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
	const spark = useMemo(() => {
		if (!latest) return []
		return [...(rows ?? [])]
			.filter((r) => r.system === latest.system && !r.error)
			.reverse()
			.map((r) => ({ t: r.timestamp, download: r.download }))
	}, [rows, latest])

	if (!rows || !latest) return null

	return (
		<Card className="px-4 py-3 flex-1 min-w-[16rem] basis-[20rem]">
			<div className="flex items-center justify-between mb-2">
				<span className="font-semibold text-sm">
					<Trans>Latest speed test</Trans>
				</span>
				<span className="text-[0.65rem] text-muted-foreground">{new Date(latest.timestamp).toLocaleDateString()}</span>
			</div>
			<div className="flex items-end justify-between gap-3">
				<div className="flex gap-4">
					<div className="flex flex-col">
						<span className="text-[0.7rem] text-muted-foreground flex items-center gap-0.5">
							<ArrowDownIcon className="size-3" />
							<Trans>Down</Trans>
						</span>
						<span className="text-xl font-bold tabular-nums">
							{mbps(latest.download)}
							<span className="text-xs font-normal text-muted-foreground ms-0.5">Mbps</span>
						</span>
					</div>
					<div className="flex flex-col">
						<span className="text-[0.7rem] text-muted-foreground flex items-center gap-0.5">
							<ArrowUpIcon className="size-3" />
							<Trans>Up</Trans>
						</span>
						<span className="text-xl font-bold tabular-nums">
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
				{spark.length > 1 && (
					<div className="w-28 h-10">
						<ResponsiveContainer width="100%" height="100%">
							<AreaChart data={spark} margin={{ top: 2, right: 0, bottom: 0, left: 0 }}>
								<defs>
									<linearGradient id="sparkdl" x1="0" y1="0" x2="0" y2="1">
										<stop offset="5%" stopColor="hsl(var(--chart-2))" stopOpacity={0.5} />
										<stop offset="95%" stopColor="hsl(var(--chart-2))" stopOpacity={0.05} />
									</linearGradient>
								</defs>
								<Area type="monotone" dataKey="download" stroke="hsl(var(--chart-2))" fill="url(#sparkdl)" strokeWidth={1.5} isAnimationActive={false} />
							</AreaChart>
						</ResponsiveContainer>
					</div>
				)}
			</div>
		</Card>
	)
}

/** Connectivity-SLA and latest-speedtest widgets shown above the systems table (fork addition). */
export function LandingWidgets() {
	return (
		<div className="flex flex-wrap gap-4 mb-4 empty:hidden">
			<SlaWidget />
			<SpeedtestWidget />
		</div>
	)
}
