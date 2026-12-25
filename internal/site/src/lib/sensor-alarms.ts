/** alarms of SNMP devices as the hub records them (internal/hub/nodeevents/alarms.go) */
export interface SensorAlarm {
	id: string
	system: string
	device: string
	name: string
	key: string
	label: string
	kind: string
	severity: "critical" | "warning"
	status: string
	value: string
	started: number
	cleared: number
}

export interface AlarmGroup {
	key: string
	name: string
	kind: string
	level: "critical" | "warning" | "over"
	status: string
	alarms: SensorAlarm[]
}

const LEVELS = ["critical", "warning", "over"]
/** most pressing first */
const KINDS = ["fire", "water", "power", "battery", "temperature", "humidity", "fan", "load", "other", "missing"]

/** alike alarms of one device together: 37 hot sensors are one thing, not 37 */
export function groupAlarms(alarms: SensorAlarm[]): AlarmGroup[] {
	const open = new Set(alarms.filter((a) => !a.cleared).map((a) => `${a.device}|${a.key}`))
	const groups = new Map<string, AlarmGroup>()
	for (const a of alarms) {
		if (a.cleared && open.has(`${a.device}|${a.key}`)) continue // it's on again
		const level = a.cleared ? "over" : a.severity
		const status = a.cleared ? "" : a.status
		const key = [a.system, a.device, a.kind, level, status].join("|")
		const g = groups.get(key)
		if (!g) groups.set(key, { key, name: a.name, kind: a.kind, level, status, alarms: [a] })
		// the same one ended more than once
		else if (!g.alarms.some((o) => o.key === a.key)) g.alarms.push(a)
	}
	const rank = (list: string[], v: string) => (list.indexOf(v) + 1 || list.length + 1)
	const out = [...groups.values()]
	for (const g of out) g.alarms.sort((a, b) => a.label.localeCompare(b.label, undefined, { numeric: true }))
	return out.sort(
		(a, b) =>
			rank(LEVELS, a.level) - rank(LEVELS, b.level) ||
			rank(KINDS, a.kind) - rank(KINDS, b.kind) ||
			b.alarms.length - a.alarms.length ||
			a.name.localeCompare(b.name)
	)
}
