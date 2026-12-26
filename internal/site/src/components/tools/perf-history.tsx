import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { memo } from "react"
import { rateText } from "@/lib/perf"
import { $allSystemsById } from "@/lib/stores"

/** The earlier performance tests, of all agents (fork addition; internal/hub/netperf_history.go). */

export interface PerfResult {
	id: string
	system: string
	at: number
	/** of the browser */
	ip: string
	user: string
	direct: boolean
	streams: number
	seconds: number
	down: number
	up: number
}
export interface PerfHistory {
	results: PerfResult[]
	known: Record<string, { name: string }>
}

/** memo: the page is drawn many times a second during a test, which this has no part in */
export const PerfHistoryTable = memo(function PerfHistoryTable({ history }: { history: PerfHistory }) {
	const { t } = useLingui()
	const systems = useStore($allSystemsById)
	const rate = (bps: number) => {
		const r = rateText(bps / 1e6)
		return `${r.value} ${r.unit}`
	}
	if (!history.results.length) return null
	return (
		<div className="mt-6">
			<h3 className="font-medium mb-2">
				<Trans>Earlier tests</Trans> <span className="text-sm font-normal text-muted-foreground">({history.results.length})</span>
			</h3>
			<div className="max-h-96 overflow-auto rounded-md border">
				<table className="w-full text-sm tabular-nums whitespace-nowrap">
					<thead className="sticky top-0 bg-card text-xs text-muted-foreground">
						<tr className="[&>th]:px-3 [&>th]:py-2 [&>th]:text-start [&>th]:font-medium">
							<th>
								<Trans>Date</Trans>
							</th>
							<th>
								<Trans>Agent</Trans>
							</th>
							<th>
								<Trans>Tested from</Trans>
							</th>
							<th>
								<Trans>Way</Trans>
							</th>
							<th>
								<Trans>Streams</Trans>
							</th>
							<th>
								<Trans>Seconds</Trans>
							</th>
							<th className="text-end!">
								<Trans>Download</Trans>
							</th>
							<th className="text-end!">
								<Trans>Upload</Trans>
							</th>
						</tr>
					</thead>
					<tbody>
						{history.results.map((r) => (
							<tr key={r.id} className="border-t [&>td]:px-3 [&>td]:py-1.5">
								<td>{new Date(r.at).toLocaleString()}</td>
								<td>{systems[r.system]?.name ?? t`Unknown`}</td>
								<td title={r.user}>
									{r.ip || t`Unknown`}
									{history.known[r.ip]?.name && <span className="text-muted-foreground"> · {history.known[r.ip].name}</span>}
								</td>
								<td className="text-muted-foreground">{r.direct ? <Trans>straight</Trans> : <Trans>through the hub</Trans>}</td>
								<td>{r.streams}</td>
								<td>{r.seconds}</td>
								<td className="text-end font-medium" style={{ color: "var(--chart-1)" }}>
									{rate(r.down)}
								</td>
								<td className="text-end font-medium" style={{ color: "var(--chart-2)" }}>
									{rate(r.up)}
								</td>
							</tr>
						))}
					</tbody>
				</table>
			</div>
		</div>
	)
})
