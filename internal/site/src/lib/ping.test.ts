import { expect, test } from "bun:test"
import { bandOf, baseline, colorOf, DEFAULT_LEVELS, levelsFor, pingStats } from "./ping"

test("the first five set the average", () => {
	expect(baseline([100, 100, 100, 100]).avg).toBeUndefined()
	expect(baseline([90, 110, 100, -1, 100, 500])).toEqual({ count: 5, avg: 100 })
	// a target that starts to answer late
	expect(baseline([-1, -1, -1, -1, -1, 200, 200, 200])).toEqual({ count: 10, avg: undefined })
	expect(baseline([-1, -1, -1, -1, -1, 200, 200, 200, 200, -1])).toEqual({ count: 10, avg: 200 })
})

test("bands", () => {
	const base = { count: 5, avg: 1000 }
	const band = (v: number, i = 9) => bandOf(v, i, base, DEFAULT_LEVELS)
	expect([band(5000, 4), band(-1, 2), band(700), band(1000), band(1001), band(1040), band(1041), band(1160), band(1161), band(9000)]).toEqual([
		"learn", "lost", "good", "good", "near", "near", "amber", "amber", "red", "red",
	])
	// lighter shades of green towards the limit
	const light = (v: number) => Number(/(\d+)%\)$/.exec(colorOf(v, 9, base, DEFAULT_LEVELS))?.[1])
	expect(light(1000)).toBeLessThan(light(1005))
	expect(light(1005)).toBeLessThan(light(1039))
})

test("the levels come down with a long way", () => {
	const at = (ms: number, l = DEFAULT_LEVELS) => {
		const { amber, red } = levelsFor(ms * 1000, l)
		return [amber, red]
	}
	expect([0, 99, 100, 199, 200, 300, 400, 600, 700, 2000].map((ms) => at(ms))).toEqual([
		[4, 16], [4, 16], [3, 15], [3, 15], [2, 14], [1, 13], [1, 12], [1, 10], [1, 9], [1, 2],
	])
	expect(at(500, { amber: 10, red: 20, drop: 0 })).toEqual([10, 20])
	expect(at(200, { amber: 0.5, red: 1.5, drop: 1 })).toEqual([0.5, 1.5])
	expect(levelsFor(undefined, DEFAULT_LEVELS)).toEqual(DEFAULT_LEVELS)
})

test("figures", () => {
	const s = pingStats([...Array.from({ length: 100 }, (_, i) => (i + 1) * 1000), -1])
	expect(s).toMatchObject({ sent: 101, answered: 100, min: 1000, max: 100_000, p95: 95_000, avg: 50_500, last: 100_000 })
	expect(s.loss).toBeCloseTo(0.99, 2)
	expect(pingStats([-1]).avg).toBeUndefined()
	expect(pingStats([7]).p95).toBe(7)
})
