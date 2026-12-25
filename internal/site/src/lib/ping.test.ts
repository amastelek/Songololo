import { expect, test } from "bun:test"
import { bandOf, baseline, colorOf, pingStats } from "./ping"

test("the first five set the average", () => {
	expect(baseline([100, 100, 100, 100]).avg).toBeUndefined()
	expect(baseline([90, 110, 100, -1, 100, 500])).toEqual({ count: 5, avg: 100 })
	// a target that starts to answer late
	expect(baseline([-1, -1, -1, -1, -1, 200, 200, 200])).toEqual({ count: 10, avg: undefined })
	expect(baseline([-1, -1, -1, -1, -1, 200, 200, 200, 200, -1])).toEqual({ count: 10, avg: 200 })
})

test("bands", () => {
	const base = { count: 5, avg: 1000 }
	const band = (v: number, i = 9) => bandOf(v, i, base)
	expect([band(5000, 4), band(-1, 2), band(700), band(1000), band(1001), band(1020), band(1021), band(1050), band(1051), band(9000)]).toEqual([
		"learn", "lost", "good", "good", "near", "near", "amber", "amber", "red", "red",
	])
	// lighter shades of green towards the limit
	const light = (v: number) => Number(/(\d+)%\)$/.exec(colorOf(v, 9, base))?.[1])
	expect(light(1000)).toBeLessThan(light(1005))
	expect(light(1005)).toBeLessThan(light(1019))
})

test("figures", () => {
	const s = pingStats([...Array.from({ length: 100 }, (_, i) => (i + 1) * 1000), -1])
	expect(s).toMatchObject({ sent: 101, answered: 100, min: 1000, max: 100_000, p95: 95_000, avg: 50_500, last: 100_000 })
	expect(s.loss).toBeCloseTo(0.99, 2)
	expect(pingStats([-1]).avg).toBeUndefined()
	expect(pingStats([7]).p95).toBe(7)
})
