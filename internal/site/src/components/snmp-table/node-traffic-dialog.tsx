import { Trans } from "@lingui/react/macro"
import { useEffect, useState } from "react"
import { Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts"
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { pb } from "@/lib/api"
import { formatBps } from "@/lib/snmp"
import { type TrafficPoint, trafficPoints } from "@/lib/snmp-history"
import type { SnmpNodeRecord, SnmpStatsRecord } from "@/types"

/**
 * A focused 24-hour traffic graph for one SNMP node (fork addition). From the device's
 * samples in snmp_stats, in bytes per second.
 */
export function NodeTrafficDialog({
	node,
	open,
	onOpenChange,
}: {
	node: SnmpNodeRecord
	open: boolean
	onOpenChange: (v: boolean) => void
}) {
	const [points, setPoints] = useState<TrafficPoint[] | null>(null)

	useEffect(() => {
		if (!open) return
		setPoints(null)
		const since = new Date(Date.now() - 24 * 3600_000).toISOString().replace("T", " ")
		// 1-minute records are kept for an hour, 10-minute ones for 12 and 20-minute ones for a day
		pb.collection<SnmpStatsRecord>("snmp_stats")
			.getFullList({
				filter: pb.filter("system={:s} && created>={:since} && (type='1m' || type='10m' || type='20m')", { s: node.system, since }),
				fields: "stats,created,type",
				sort: "created",
				requestKey: `snmp-traffic-${node.id}`,
			})
			.then((records) => setPoints(trafficPoints(records, node)))
			.catch((e) => {
				if (!(e as { isAbort?: boolean })?.isAbort) setPoints([])
			})
	}, [open, node.id, node.device, node.system])

	const fmtTime = (ts: number) => new Date(ts).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })

	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent className="sm:max-w-2xl">
				<DialogHeader>
					<DialogTitle>
						<Trans>24-hour traffic · {node.name}</Trans>
					</DialogTitle>
				</DialogHeader>
				{points === null ? (
					<p className="text-sm text-muted-foreground py-8 text-center">
						<Trans>Loading…</Trans>
					</p>
				) : points.length < 2 ? (
					<p className="text-sm text-muted-foreground py-8 text-center">
						<Trans>Not enough history yet — a couple of polls are needed before a graph can be drawn.</Trans>
					</p>
				) : (
					<div className="h-72 w-full mt-1">
						<div className="flex items-center gap-4 text-xs text-muted-foreground mb-1">
							<span className="flex items-center gap-1.5">
								<span className="inline-block size-2.5 rounded-sm" style={{ background: "var(--chart-1)" }} />
								<Trans>Download</Trans>
							</span>
							<span className="flex items-center gap-1.5">
								<span className="inline-block size-2.5 rounded-sm" style={{ background: "var(--chart-2)" }} />
								<Trans>Upload</Trans>
							</span>
						</div>
						<ResponsiveContainer width="100%" height="88%">
							<AreaChart data={points} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
								<defs>
									<linearGradient id="trIn" x1="0" y1="0" x2="0" y2="1">
										<stop offset="5%" stopColor="var(--chart-1)" stopOpacity={0.4} />
										<stop offset="95%" stopColor="var(--chart-1)" stopOpacity={0.05} />
									</linearGradient>
									<linearGradient id="trOut" x1="0" y1="0" x2="0" y2="1">
										<stop offset="5%" stopColor="var(--chart-2)" stopOpacity={0.4} />
										<stop offset="95%" stopColor="var(--chart-2)" stopOpacity={0.05} />
									</linearGradient>
								</defs>
								<CartesianGrid vertical={false} strokeOpacity={0.3} />
								<XAxis dataKey="t" type="number" domain={["dataMin", "dataMax"]} tickFormatter={fmtTime} fontSize={11} minTickGap={50} />
								<YAxis width={76} fontSize={11} tickFormatter={(v) => formatBps(v).replace(" ", "\u00a0")} />
								<Tooltip
									isAnimationActive={false}
									labelFormatter={(v) => fmtTime(v as number)}
									formatter={(v: number, name) => [formatBps(v), name]}
									contentStyle={{ fontSize: 12, background: "var(--popover)", borderColor: "var(--border)", borderRadius: 6 }}
									labelStyle={{ color: "var(--popover-foreground)" }}
								/>
								<Area type="monotone" dataKey="in" name="Download" stroke="var(--chart-1)" fill="url(#trIn)" strokeWidth={1.5} isAnimationActive={false} />
								<Area type="monotone" dataKey="out" name="Upload" stroke="var(--chart-2)" fill="url(#trOut)" strokeWidth={1.5} isAnimationActive={false} />
							</AreaChart>
						</ResponsiveContainer>
					</div>
				)}
			</DialogContent>
		</Dialog>
	)
}
