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
