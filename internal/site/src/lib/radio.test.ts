import { expect, test } from "bun:test"
import { DEFAULT_STATION, readSettings, retryAfter, STATIONS } from "./radio"

test("settings", () => {
	const standard = { on: false, station: "hot1027", volume: 50 }
	expect(readSettings(null)).toEqual(standard)
	expect(readSettings("nonsense")).toEqual(standard)
	expect(readSettings("null")).toEqual(standard)
	expect(readSettings('{"on":true,"station":"radio702","volume":300}')).toEqual({ on: true, station: "radio702", volume: 100 })
	expect(readSettings('{"on":"yes","station":"toString","volume":"x"}')).toEqual(standard)
})

test("stations", () => {
	expect(STATIONS[DEFAULT_STATION].name).toBe("Hot 102.7FM")
	for (const s of Object.values(STATIONS)) for (const u of s.streams) expect(u).toStartWith("https://")
})

test("tries again less and less often", () => {
	expect([0, 1, 2, 3, 6, 9, 12, 30].map((n) => retryAfter(n, 3))).toEqual([0.5, 0.5, 0.5, 5, 10, 20, 40, 60])
})
