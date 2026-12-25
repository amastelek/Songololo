/** what a ticker reading is about (fork addition) */
export type SensorKind = "env" | "cooling" | "power"

const POWER_UNITS = new Set(["W", "kW", "VA", "kVA", "kWh", "MWh", "A", "V"])
/** host and identification values the agent files under "health" that aren't sensors */
const NOT_SENSORS = /^(h\.(cpu|mem|memtotal|uptime)|id\.|tb\.)/

export function isSensorReading(m: { c: string; k: string }): boolean {
	return (m.c === "power" || m.c === "cooling" || m.c === "health") && !NOT_SENSORS.test(m.k)
}

/**
 * Electrical readings are power whatever device they're on; the rest of a cooling unit is
 * cooling; everything else (AKCP/NetBotz probes, switch temperatures) is environmental. The
 * agent files environment probes under "cooling" too, so the device type decides.
 */
export function sensorKind(category: string, unit: string | undefined, deviceType: string): SensorKind {
	if (category === "power" || POWER_UNITS.has(unit ?? "")) return "power"
	if (deviceType === "cooling") return "cooling"
	if (deviceType === "sensor") return "env"
	return category === "cooling" ? "cooling" : "env"
}

/** settings, limits and totals: numbers that say nothing about how things are */
const SETTINGS = /set ?-?po?i?n?ts?\b|\bsp\b|threshold|budget|\bpeak\b|hysteresis|dead ?band|differential|\blimits?\b/i
const SETTING_KEYS = /^(cs\.(tt|ts)\.|lgc\.|ups\.al\.|h\.poebudget|cs\.psu$)/

export interface TickerMetric {
	c?: string
	k: string
	l: string
	v?: number
	u?: string
	t?: string
	s?: string
}

/**
 * what the ticker shows for a metric: its number, the state in words, or nothing. A contact's
 * 0 or 1 becomes OK or the device's status, a power supply shows "ok" rather than 1.
 */
export function tickerValue(m: TickerMetric): { v: number } | { state: string } | null {
	if (SETTING_KEYS.test(m.k) || SETTINGS.test(m.l)) return null
	if (m.k.startsWith("ak.s.")) {
		if (!m.s) return null // a buzzer or a relay
		return { state: m.s === "Normal" ? "OK" : m.s }
	}
	if (typeof m.v === "number") return m.t ? { state: m.t } : { v: m.v }
	return m.t && /^system status$/i.test(m.l) ? { state: m.t } : null
}

export type Tone = "good" | "bad" | "neutral"

/** whether a change is good news; null for a counter, which only ever goes up */
export function changeTone(key: string, unit: string, from: number, to: number): Tone | null {
	if (/^[kM]?Wh$/.test(unit)) return null
	const up = to > from
	if (/^°?[CF]$/.test(unit)) return up ? "bad" : "good"
	if (/^ups\.(charge|runtime)$/.test(key)) return up ? "good" : "bad"
	// a load that is suddenly gone is a tripped breaker or a dead device
	if (["W", "kW", "A", "VA", "kVA"].includes(unit) && to === 0) return "bad"
	return "neutral"
}
