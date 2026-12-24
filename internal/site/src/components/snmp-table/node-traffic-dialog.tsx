import { Trans } from "@lingui/react/macro"
import { useEffect, useState } from "react"
import { Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts"
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { pb } from "@/lib/api"
import { formatBps } from "@/lib/snmp"
import type { SnmpNodeRecord, SnmpStatsRecord } from "@/types"

interface Point {
	t: number
	in: number
	out: number
}

/**
 * A focused 24-hour traffic graph for one SNMP node (fork addition). Reads the 20-minute
 * snmp_stats rollups (kept one day) and pulls this node's in/out bytes-per-second samples.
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
	const [points, setPoints] = useState<Point[] | null>(null)

	useEffect(() => {
		if (!open) return
		setPoints(null)
		const since = new Date(Date.now() - 24 * 3600_000).toISOString().replace("T", " ")
		// Pull every tier that can cover the last 24h (1-minute kept 1h, 10-minute 12h,
		// 20-minute 1 day) and draw whichever has the most points — so a freshly started
		// system still shows its recent fine-grained history instead of "not enough yet".
		pb.collection<SnmpStatsRecord & { type: string }>("snmp_stats")
			.getFullList({
				filter: pb.filter("system={:s} && created>={:since} && (type='1m' || type='10m' || type='20m')", { s: node.system, since }),
				fields: "stats,created,type",
				sort: "created",
				requestKey: `snmp-traffic-${node.id}`,
			})
			.then((records) => {
				const byTier: Record<string, Point[]> = { "1m": [], "10m": [], "20m": [] }
				for (const r of records) {
					const st = r.stats?.find((x) => x.i === node.id)
					if (!st?.b) continue
					byTier[r.type]?.push({ t: new Date(r.created).getTime(), in: st.b[0], out: st.b[1] })
				}
				// prefer the coarser tier when it has real coverage, else the richest tier
				const best = ["20m", "10m", "1m"]
					.map((k) => byTier[k])
					.reduce((a, b) => (b.length > a.length ? b : a), [] as Point[])
				setPoints(best)
			})
			.catch((e) => {
				if (!(e as { isAbort?: boolean })?.isAbort) setPoints([])
			})
	}, [open, node.id, node.system])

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
								<span className="inline-block size-2.5 rounded-sm" style={{ background: "hsl(var(--chart-2))" }} />
								<Trans>Download</Trans>
							</span>
							<span className="flex items-center gap-1.5">
								<span className="inline-block size-2.5 rounded-sm" style={{ background: "hsl(var(--chart-1))" }} />
								<Trans>Upload</Trans>
							</span>
						</div>
						<ResponsiveContainer width="100%" height="88%">
							<AreaChart data={points} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
								<defs>
									<linearGradient id="trIn" x1="0" y1="0" x2="0" y2="1">
										<stop offset="5%" stopColor="hsl(var(--chart-2))" stopOpacity={0.4} />
										<stop offset="95%" stopColor="hsl(var(--chart-2))" stopOpacity={0.05} />
									</linearGradient>
									<linearGradient id="trOut" x1="0" y1="0" x2="0" y2="1">
										<stop offset="5%" stopColor="hsl(var(--chart-1))" stopOpacity={0.4} />
										<stop offset="95%" stopColor="hsl(var(--chart-1))" stopOpacity={0.05} />
									</linearGradient>
								</defs>
								<CartesianGrid vertical={false} strokeOpacity={0.3} />
								<XAxis dataKey="t" type="number" domain={["dataMin", "dataMax"]} tickFormatter={fmtTime} fontSize={11} minTickGap={50} />
								<YAxis width={66} fontSize={11} tickFormatter={(v) => formatBps(v)} />
								<Tooltip
									isAnimationActive={false}
									labelFormatter={(v) => fmtTime(v as number)}
									formatter={(v: number, name) => [formatBps(v), name]}
									contentStyle={{ fontSize: 12 }}
								/>
								<Area type="monotone" dataKey="in" name="Download" stroke="hsl(var(--chart-2))" fill="url(#trIn)" strokeWidth={1.5} isAnimationActive={false} />
								<Area type="monotone" dataKey="out" name="Upload" stroke="hsl(var(--chart-1))" fill="url(#trOut)" strokeWidth={1.5} isAnimationActive={false} />
							</AreaChart>
						</ResponsiveContainer>
					</div>
				)}
			</DialogContent>
		</Dialog>
	)
}
