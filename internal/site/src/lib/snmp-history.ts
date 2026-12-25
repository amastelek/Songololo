import type { SnmpNodeStats, SnmpStatsRecord } from "@/types"

/**
 * A device's sample in a stats record. The samples carry the id of the device
 * (snmp_devices), not of its row in the table (snmp_nodes).
 */
export function deviceSample(record: Pick<SnmpStatsRecord, "stats">, node: { device: string }): SnmpNodeStats | undefined {
	return record.stats?.find((s) => s.i === node.device)
}

export const recordTime = (r: { created: string }) => new Date(r.created.replace(" ", "T")).getTime()

export interface TrafficPoint {
	t: number
	in: number
	out: number
}

/**
 * The traffic of the last day from records of every length: the 20-minute averages, and
 * shorter ones where those don't reach, for the last minutes and a system just started.
 */
export function trafficPoints(records: Pick<SnmpStatsRecord, "stats" | "created" | "type">[], node: { device: string }): TrafficPoint[] {
	let points: TrafficPoint[] = []
	for (const type of ["20m", "10m", "1m"]) {
		const first = points[0]?.t ?? Number.POSITIVE_INFINITY
		const last = points.at(-1)?.t ?? Number.NEGATIVE_INFINITY
		const more = records.flatMap((r) => {
			const s = r.type === type && deviceSample(r, node)
			// no traffic at all isn't stored
			return s ? [{ t: recordTime(r), in: s.b?.[0] ?? 0, out: s.b?.[1] ?? 0 }] : []
		})
		points = [...points, ...more.filter((p) => p.t < first || p.t > last)].sort((a, b) => a.t - b.t)
	}
	return points
}
