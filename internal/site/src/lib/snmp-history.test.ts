import { expect, test } from "bun:test"
import { deviceSample, trafficPoints } from "./snmp-history"

const node = { id: "1b97d0bc", device: "r7e9925koz3k1ox" } // as in snmp_nodes
const rec = (type: string, time: string, b?: [number, number]) => ({
	type,
	created: `2026-12-25 ${time}:00.004Z`,
	stats: [{ i: "other", n: "SW", b: [9, 9] as [number, number] }, { i: "r7e9925koz3k1ox", n: "CRAC", b }],
})

test("samples are found by the device's id, not the row's", () => {
	expect(deviceSample(rec("1m", "10:00", [1, 2]), node)?.b).toEqual([1, 2])
	expect(deviceSample(rec("1m", "10:00"), { device: node.id })).toBeUndefined()
})

test("the day from the averages, the last minutes from the short records", () => {
	const points = trafficPoints(
		[
			rec("20m", "10:00", [1, 1]),
			rec("20m", "10:20", [2, 2]),
			rec("10m", "09:50", [3, 3]),
			rec("10m", "10:10", [8, 8]),
			rec("10m", "10:30", [4, 4]),
			rec("1m", "10:29", [8, 8]),
			rec("1m", "10:31", [5, 5]),
			rec("1m", "10:32"),
			rec("120m", "10:40", [8, 8]),
		],
		node
	)
	expect(points.map((p) => p.in)).toEqual([3, 1, 2, 4, 5, 0])
	expect(points[0].t).toBe(Date.UTC(2026, 11, 25, 9, 50, 0, 4))
	expect(trafficPoints([], node)).toEqual([])
})
