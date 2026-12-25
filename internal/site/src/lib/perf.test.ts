import { expect, test } from "bun:test"
import { streamId } from "./iperf3"
import { gaugeShare, mbpsOf, niceMax, type Point, pushPoint, rateText } from "./perf"

test("rates", () => {
	expect(mbpsOf(125_000_000, 1)).toBe(1000)
	let p: Point[] = []
	for (let i = 1; i <= 20; i++) p = pushPoint(p, { at: i / 10, bytes: i * 1_250_000 }) // 100 Mbps
	expect(p[0].mbps).toBeCloseTo(100)
	expect(p[19].mbps).toBeCloseTo(100)
	expect(rateText(941.4)).toEqual({ value: "941", unit: "Mbps" })
	expect(rateText(2345)).toEqual({ value: "2.35", unit: "Gbps" })
})

test("scales", () => {
	expect([0, 7, 93, 180, 941, 2345].map(niceMax)).toEqual([100, 10, 100, 200, 1000, 2500])
	expect([0, 1, 100, 10_000, 90_000].map(gaugeShare)).toEqual([0, 0, 0.5, 1, 1])
	expect([0, 1, 2, 3].map(streamId)).toEqual([1, 3, 4, 5])
})
