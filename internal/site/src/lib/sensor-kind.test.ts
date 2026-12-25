import { expect, test } from "bun:test"
import { isSensorReading, sensorKind } from "./sensor-kind"
import { foldSnmpDuplicates } from "./snmp-dedup"

test("sensor kinds", () => {
	expect(sensorKind("cooling", "C", "sensor")).toBe("env") // AKCP probe
	expect(sensorKind("health", "C", "switch")).toBe("env")
	expect(sensorKind("cooling", "%RH", "cooling")).toBe("cooling")
	expect(sensorKind("cooling", "kW", "cooling")).toBe("power")
	expect(sensorKind("power", "%", "pdu")).toBe("power")
	expect(isSensorReading({ c: "health", k: "h.uptime" })).toBe(false)
	expect(isSensorReading({ c: "health", k: "cs.t.1" })).toBe(true)
})

test("fold keeps a stable row and ignores filler serials", () => {
	const n = (id: string, host: string, serial: string, base_mac = "", status = "up", system = "a") => ({ id, host, serial, base_mac, status, system })
	const out = foldSnmpDuplicates([n("2", "10.0.0.2", "FOC1"+"943"), n("1", "10.0.0.1", "FOC1943"), n("3", "10.0.0.3", "0"), n("4", "10.0.0.4", "0")])
	expect(out.map((x) => [x.id, x._altHosts])).toEqual([["1", ["10.0.0.2"]], ["3", undefined], ["4", undefined]])
	expect(foldSnmpDuplicates([n("1", "a", "FOC1943", "", "down"), n("2", "b", "FOC1943")])[0].id).toBe("2")
	expect(foldSnmpDuplicates([n("1", "a", "FOC1943"), n("2", "b", "FOC1943", "", "up", "b")]).length).toBe(2)
	expect(foldSnmpDuplicates([n("1", "a", "FGVM1V0000000000"), n("2", "b", "FGVM1V0000000000")]).length).toBe(2)
})
