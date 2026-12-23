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

function SlaStat({ label, p }: { label: React.ReactNode; p: SlaPeriod }) {
	return (
		<div className="flex flex-col items-center px-3 flex-1">
			<span className="text-[0.7rem] uppercase tracking-wide text-muted-foreground">{label}</span>
			<span className={cn("text-2xl font-bold tabular-nums", slaClass(p.sla))}>
				{p.sla === null ? "—" : `${p.sla.toFixed(p.sla >= 99.95 ? 2 : 2)}%`}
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
		<Card className="px-4 py-4 flex-1 min-w-[18rem]">
			<div className="flex items-center justify-between mb-3">
				<span className="font-semibold text-sm">
					<Trans>Internet SLA</Trans>
				</span>
				<span className="text-[0.7rem] text-muted-foreground">
					<Trans>uptime · {sla.monitors} probes</Trans>
				</span>
			</div>
			<div className="flex divide-x">
				<SlaStat label={<Trans>Hour</Trans>} p={sla.hour} />
				<SlaStat label={<Trans>Day</Trans>} p={sla.day} />
				<SlaStat label={<Trans>Month</Trans>} p={sla.month} />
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
		<Card className="px-4 py-4 flex-1 min-w-[18rem]">
			<div className="flex items-center justify-between mb-2">
				<span className="font-semibold text-sm">
					<Trans>Latest speed test</Trans>
				</span>
				<span className="text-[0.7rem] text-muted-foreground">{new Date(latest.timestamp).toLocaleDateString()}</span>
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

/** SLA and latest-speedtest widgets shown above the systems table (fork addition). */
export function LandingWidgets() {
	return (
		<div className="flex flex-wrap gap-4 mb-4 empty:hidden">
			<SlaWidget />
			<SpeedtestWidget />
		</div>
	)
}
