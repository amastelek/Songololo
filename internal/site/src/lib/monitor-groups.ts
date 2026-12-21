/**
 * Songololo: network monitor groups. A group is shown and charted like a single
 * monitor whose values are the average of its members.
 */
import { useEffect, useState } from "react"
import { pb } from "@/lib/api"
import type { MonitorStats, NetworkMonitorGroupRecord, NetworkMonitorRecord, NetworkMonitorStatsRecord } from "@/types"

/** Row id of a group, kept apart from monitor ids */
export const groupRowId = (groupId: string) => `group:${groupId}`

export const isGroupRow = (monitor?: NetworkMonitorRecord | null) => !!monitor?.groupMembers

const minOrZero = (values: number[]) => (values.length ? Math.min(...values) : 0)

const avg = (values: number[]) => (values.length ? values.reduce((a, b) => a + b, 0) / values.length : 0)

/**
 * Builds one synthetic monitor row per group from its members' latest values:
 * response and 1h values are averaged over members that answered, min/max are the
 * extremes, loss is the average loss.
 */
export function buildGroupRows(groups: NetworkMonitorGroupRecord[], monitors: NetworkMonitorRecord[]) {
	const byGroup = new Map<string, NetworkMonitorRecord[]>()
	for (const m of monitors) {
		if (!m.group) continue
		const list = byGroup.get(m.group) ?? []
		list.push(m)
		byGroup.set(m.group, list)
	}
	const rows: NetworkMonitorRecord[] = []
	for (const group of groups) {
		const members = byGroup.get(group.id) ?? []
		const active = members.filter((m) => m.enabled)
		const answered = active.filter((m) => m.res > 0)
		const protocols = new Set(members.map((m) => m.protocol))
		const updated = members.reduce((latest, m) => (m.updated > latest ? m.updated : latest), "")
		const withHistory = active.filter((m) => m.resAvg1h > 0 || m.loss1h > 0)
		rows.push({
			id: groupRowId(group.id),
			groupId: group.id,
			groupMembers: members.map((m) => m.id),
			system: group.system,
			name: group.name,
			target: members.map((m) => m.target).join(", "),
			protocol: (protocols.size === 1 ? [...protocols][0] : "icmp") as NetworkMonitorRecord["protocol"],
			port: 0,
			server: "",
			skipTlsVerify: false,
			ipVersion: 0,
			statusCodes: "",
			res: Math.round(avg(answered.map((m) => m.res))),
			resAvg1h: Math.round(avg(active.filter((m) => m.resAvg1h > 0).map((m) => m.resAvg1h))),
			resMin1h: minOrZero(active.map((m) => m.resMin1h).filter((v) => v > 0)),
			resMax1h: Math.max(0, ...active.map((m) => m.resMax1h || 0)),
			loss: 0,
			loss1h: avg(withHistory.map((m) => m.loss1h || 0)),
			interval: members.length ? Math.min(...members.map((m) => m.interval)) : 0,
			enabled: active.length > 0,
			certInfo: null,
			updated,
		})
	}
	return rows
}

/**
 * Combines member stats into one series keyed by the group row id: average of the
 * members' average response, lowest min, highest max and average loss per point.
 */
export function combineGroupStats(
	records: NetworkMonitorStatsRecord[],
	memberIds: string[],
	groupId: string
): NetworkMonitorStatsRecord[] {
	const out: NetworkMonitorStatsRecord[] = []
	for (const record of records) {
		if (!record.stats) {
			out.push(record)
			continue
		}
		const stats = memberIds.map((id) => record.stats[id]).filter(Boolean) as MonitorStats[]
		if (!stats.length) continue
		const responding = stats.filter((s) => s.res_avg != null)
		const mins = stats.map((s) => s.res_min).filter((v): v is number => v != null)
		const maxs = stats.map((s) => s.res_max).filter((v): v is number => v != null)
		const combined: MonitorStats = {
			res_avg: responding.length ? avg(responding.map((s) => s.res_avg as number)) : null,
			res_min: mins.length ? Math.min(...mins) : null,
			res_max: maxs.length ? Math.max(...maxs) : null,
			loss: avg(stats.map((s) => s.loss)),
		}
		out.push({ created: record.created, stats: { [groupId]: combined } })
	}
	return out
}

/** Groups of one system, or of all systems, kept up to date */
export function useMonitorGroups(systemId?: string) {
	const [groups, setGroups] = useState<NetworkMonitorGroupRecord[]>([])
	useEffect(() => {
		let cancelled = false
		let unsubscribe: (() => void) | undefined
		const filter = systemId ? pb.filter("system={:s}", { s: systemId }) : undefined
		const load = () =>
			pb
				.collection<NetworkMonitorGroupRecord>("network_monitor_groups")
				.getFullList({ fields: "id,system,name", filter, sort: "name", requestKey: null })
				.then((items) => !cancelled && setGroups(items))
				.catch((e) => console.error("Failed to load monitor groups", e))
		load()
		pb.collection("network_monitor_groups")
			.subscribe("*", () => load(), filter ? { filter } : undefined)
			.then((u) => {
				unsubscribe = u
				if (cancelled) u()
			})
			.catch(() => {})
		return () => {
			cancelled = true
			unsubscribe?.()
		}
	}, [systemId])
	return groups
}
