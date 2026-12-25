import type { SnmpNodeRecord } from "@/types"

/** a serial that really identifies a chassis, not a filler like "0", "N/A" or "None" */
function realSerial(s?: string) {
	const v = (s ?? "").trim()
	// nor the placeholder unlicensed virtual appliances share, like FGVM0000000000
	return v.length >= 5 && /[1-9]/.test(v) && !/0{8}/.test(v) ? v.toUpperCase() : ""
}

/**
 * One physical switch or router can be polled at several IPs and show up as several nodes
 * (fork addition). Fold those of one agent together by chassis serial, else base MAC. The row
 * kept is one that's up, then the lowest device id, so it doesn't jump between IPs as the
 * polls alternate; the other IPs are listed on it.
 */
export function foldSnmpDuplicates<T extends Pick<SnmpNodeRecord, "id" | "system" | "host" | "status" | "serial" | "base_mac">>(
	nodes: T[]
): (T & { _altHosts?: string[] })[] {
	const groups = new Map<string, T[]>()
	for (const n of nodes) {
		const serial = realSerial(n.serial)
		const key = serial ? `s:${n.system}:${serial}` : n.base_mac ? `m:${n.system}:${n.base_mac}` : `id:${n.id}`
		const g = groups.get(key)
		if (g) g.push(n)
		else groups.set(key, [n])
	}
	return [...groups.values()].map((g) => {
		if (g.length === 1) return g[0]
		const rank = (n: T) => (n.status === "up" ? 0 : 1)
		const [rep, ...rest] = [...g].sort((a, b) => rank(a) - rank(b) || a.id.localeCompare(b.id))
		const alts = [...new Set(rest.map((m) => m.host).filter((h) => h && h !== rep.host))].sort()
		return alts.length ? { ...rep, _altHosts: alts } : rep
	})
}
