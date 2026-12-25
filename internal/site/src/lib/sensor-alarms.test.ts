import { expect, test } from "bun:test"
import { type SensorAlarm, groupAlarms, mixAlarms, valueRange } from "./sensor-alarms"
import { changeTone, tickerValue } from "./sensor-kind"

const alarm = (o: Partial<SensorAlarm>): SensorAlarm => ({
	id: "", system: "s", device: "d", name: "Janitor", key: "k", label: "L", kind: "temperature",
	severity: "critical", status: "High critical", value: "30 °C", started: 1, cleared: 0, ...o,
})

test("alike alarms are one group, the most pressing first", () => {
	const hot = Array.from({ length: 37 }, (_, i) => alarm({ key: `ak.t.${i}`, label: `Temperature R1C${i}` }))
	const g = groupAlarms([
		alarm({ key: "h", kind: "humidity", severity: "warning", status: "Low warning" }),
		...hot,
		alarm({ key: "v", kind: "fire", status: "Critical", label: "Vesda" }),
		alarm({ key: "old", cleared: 5 }),
		alarm({ key: "old", cleared: 9 }),
		alarm({ key: "ak.t.3", cleared: 5 }), // on again
	])
	expect(g.map((x) => [x.level, x.kind, x.alarms.length])).toEqual([
		["critical", "fire", 1],
		["critical", "temperature", 37],
		["warning", "humidity", 1],
		["over", "temperature", 1],
	])
	expect(g[1].alarms[10].label).toBe("Temperature R1C10")
})

test("what the ticker shows", () => {
	expect(tickerValue({ k: "ak.s.1", l: "Vesda", v: 0, s: "Normal" })).toEqual({ state: "OK" })
	expect(tickerValue({ k: "ak.s.1", l: "Vesda", v: 0, s: "Critical" })).toEqual({ state: "Critical" })
	expect(tickerValue({ k: "ak.s.9", l: "Buzzer", v: 0 })).toBeNull()
	expect(tickerValue({ k: "cs.f.1", l: "Fan 1", v: 1, t: "normal" })).toEqual({ state: "normal" })
	expect(tickerValue({ k: "lgp.4123", l: "System Status", t: "Normal Operation" })).toEqual({ state: "Normal Operation" })
	expect(tickerValue({ k: "lgp.1", l: "Model", t: "PEX" })).toBeNull()
	for (const l of ["Air Temperature Set Point", "Setpoint", "Cooling setpt", "Return temp SP", "Temp threshold", "Power peak"])
		expect(tickerValue({ k: "x", l, v: 1 })).toBeNull()
	for (const l of ["Supply Air Temperature", "Points read", "Power"]) expect(tickerValue({ k: "x", l, v: 1 })).toEqual({ v: 1 })
})

test("arrow colours", () => {
	expect(changeTone("ak.t.1", "°C", 20, 21)).toBe("bad")
	expect(changeTone("ups.charge", "%", 100, 90)).toBe("bad")
	expect(changeTone("sys.kwh", "kWh", 1, 2)).toBeNull()
	expect(changeTone("pdu1.power", "W", 900, 0)).toBe("bad")
	expect(changeTone("pdu1.power", "W", 900, 950)).toBe("neutral")
})

test("alarms among the readings", () => {
	const mixed = mixAlarms(["A", "B"], Array.from({ length: 25 }, (_, i) => i))
	const at = mixed.flatMap((x, i) => ("alarm" in x ? [`${i}${x.alarm}`] : []))
	expect(at).toEqual(["0A", "1B", "10A", "19B", "28A"])
	expect(mixed.length).toBe(25 + 5)
	expect(mixAlarms([], [1, 2])).toEqual([{ reading: 1 }, { reading: 2 }])
	expect(valueRange([alarm({ value: "29 °C" }), alarm({ value: "27.5 °C" })])).toBe("27.5–29 °C")
	expect(valueRange([alarm({ value: "" }), alarm({ value: "30 °C" })])).toBe("")
})
