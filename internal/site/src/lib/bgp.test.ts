import { expect, test } from "bun:test"
import { histogram, type PlayData, Replay, shortName } from "./bgp"

const H = 3600_000
const data: PlayData = {
	prefix: "192.0.2.0/24", start: 0, end: 24 * H, names: { 3: "UP-AS Upstream Ltd, ZA" },
	sources: [{ asn: 1, rrc: "00", ip: "a" }, { asn: 2, rrc: "01", ip: "b" }, { asn: 5, rrc: "01", ip: "c" }],
	paths: [[1, 3, 9], [2, 3, 3, 9], [2, 4, 9], [5, 2, 4, 9]],
	initial: [[0, 0], [1, 1]],
	events: [[1 * H, 0, 0], [2 * H, 1, 2], [3 * H, 1, -1], [3 * H, 2, 3], [4 * H, 1, 1]],
}
const counts = (r: Replay) => Object.fromEntries([...r.edges.values()].filter((e) => e.count).map((e) => [e.key, e.count]))

test("the day goes by, and back", () => {
	const r = new Replay(data)
	expect([r.origin, r.changes.length, r.same, r.reached]).toEqual([9, 4, 1, 2])
	expect(counts(r)).toEqual({ "1>3": 1, "3>9": 2, "2>3": 1 })
	expect(r.advance(2.5 * H, 99)).toEqual([{ at: 2 * H, source: 1, from: 1, to: 2 }])
	expect(counts(r)).toEqual({ "1>3": 1, "3>9": 1, "2>4": 1, "4>9": 1 })
	expect(r.upstreams()).toEqual([{ asn: 3, count: 1 }, { asn: 4, count: 1 }])
	// two at once, one at a time: the clock waits
	expect(r.advance(H, 1)).toHaveLength(1)
	expect([r.now, r.reached]).toEqual([3 * H, 1])
	expect(r.advance(H, 1)).toHaveLength(1)
	expect(r.advance(99 * H, 99)).toHaveLength(1)
	expect([r.now, r.next, r.reached]).toEqual([24 * H, 4, 3])
	const end = counts(r)
	r.seek(0)
	expect(counts(r)).toEqual({ "1>3": 1, "3>9": 2, "2>3": 1 })
	r.seek(24 * H)
	expect(counts(r)).toEqual(end)
	for (const e of r.edges.values()) expect([...e.ups.values()].reduce((a, b) => a + b, 0)).toBe(e.count)
	expect(r.allUpstreams()).toEqual([3, 4])
	expect(histogram(r).reduce((n, b) => n + b.moved * 10 + b.gone, 0)).toBe(31)
})

test("every network has a place of its own", () => {
	const paths = Array.from({ length: 300 }, (_, i) => [1000 + i, 100 + (i % 20), 10 + (i % 4), 7, 9])
	paths.push([5000, 5001]) // of another origin
	const r = new Replay({ ...data, paths, sources: paths.map(() => data.sources[0]), initial: paths.map((_, i) => [i, i]), events: [] })
	expect(r.origin).toBe(9)
	expect(Math.hypot(r.nodes.get(7)?.x ?? 9, r.nodes.get(7)?.y ?? 9)).toBe(0) // the only upstream is in the middle
	expect(r.nodes.get(9)?.y).toBeCloseTo(0)
	expect(r.nodes.get(9)?.x).toBeGreaterThan(0.1)
	const spots = new Set([...r.nodes.values()].map((n) => `${n.x.toFixed(3)} ${n.y.toFixed(3)}`))
	expect(spots.size).toBe(r.nodes.size)
	for (const n of r.nodes.values()) expect(Math.hypot(n.x, n.y)).toBeLessThanOrEqual(1.0001)
})

test("nothing at all", () => {
	const r = new Replay({ ...data, sources: [], paths: [], initial: [], events: [] })
	expect([r.nodes.size, r.changes.length, r.upstreams().length]).toEqual([0, 0, 0])
})

test("names", () => {
	expect(["SEACOM-AS SEACOM Limited, MU", "GOOGLE - Google LLC, US", "HURRICANE, US", undefined].map((x) => shortName(x))).toEqual(["SEACOM Limited", "Google LLC", "HURRICANE", ""])
})
