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

/** "27–29 °C" for readings in one unit, "" when there is nothing to sum up */
export function valueRange(alarms: SensorAlarm[]): string {
	const parsed = alarms.map((a) => /^(-?[\d.]+) (\S+)$/.exec(a.value))
	const unit = parsed[0]?.[2]
	if (!unit || parsed.some((m) => m?.[2] !== unit)) return ""
	const v = parsed.map((m) => Number(m?.[1]))
	const [low, high] = [Math.min(...v), Math.max(...v)]
	return `${low === high ? low : `${low}–${high}`} ${unit}`
}

/** how many readings pass between two alarms */
const EVERY = 8

/**
 * The alarms among the readings: all of them first, then one after every few readings in
 * turn, since a full round of the ticker takes many minutes.
 */
export function mixAlarms<A, R>(alarms: A[], readings: R[]): ({ alarm: A } | { reading: R })[] {
	const out: ({ alarm: A } | { reading: R })[] = alarms.map((alarm) => ({ alarm }))
	readings.forEach((reading, i) => {
		out.push({ reading })
		if (alarms.length && (i + 1) % EVERY === 0 && i + 1 < readings.length) out.push({ alarm: alarms[((i + 1) / EVERY - 1) % alarms.length] })
	})
	return out
}
