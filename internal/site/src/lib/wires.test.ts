import { expect, test } from "bun:test"
import { spread, toAccessPoint, type Wire, wireKind, wirePath, wiresOf, placeLabels, trafficOf } from "./wires"

const wires: Wire[] = [
	{ a: "sw", b: "ap", aPort: "Gi0/1", how: "lldp" },
	{ a: "core", b: "sw", aPort: "1", bPort: "Gi0/48", how: "mac" },
]

test("seen from the device", () => {
	expect(wiresOf("sw", wires).map((w) => [w.to, w.port, w.toPort])).toEqual([
		["ap", "Gi0/1", undefined],
		["core", "Gi0/48", "1"],
	])
	expect(wiresOf("pdu", wires)).toEqual([])
})

test("the course of a wire", () => {
	const at = (left: number, top: number) => ({ left, right: left + 100, top, bottom: top + 20 })
	expect(wirePath(at(0, 0), at(200, 0), 10, 10)).toBe("M100 10C145 10 155 10 200 10")
	// the same from the other end
	expect(wirePath(at(200, 0), at(0, 0), 10, 10)).toBe("M100 10C145 10 155 10 200 10")
	// above each other: out and back in on the right
	expect(wirePath(at(0, 0), at(0, 100), 10, 110)).toBe("M100 10C134 10 134 110 100 110")
	const ys = spread(48, 0, 28)
	expect(ys[0]).toBeGreaterThanOrEqual(3)
	expect(ys[47]).toBeLessThanOrEqual(25)
	expect(spread(1, 0, 20)).toEqual([10])
})

test("the kinds of wires", () => {
	const at = (category: string, placed = true) => ({ category, placed })
	const [lldp, mac] = wires
	expect(wireKind(lldp, at("switch"), at("ap"))).toBe("told")
	expect(wireKind(mac, at("switch"), at("pdu"))).toBe("mac")
	expect(wireKind(mac, at("switch"), at("switch"))).toBe("switches")
	expect(wireKind(lldp, at("switch"), at("switch", false))).toBe("loose")
	expect(toAccessPoint(at("ap", false), at("switch"))).toBe(true)
	expect(toAccessPoint(at("router"), at("switch"))).toBe(false)
})

test("traffic and labels", () => {
	const w: Wire = { a: "x", b: "y", how: "mac", ab: 10, ba: 20 }
	expect(trafficOf(w, "x")).toEqual({ out: 10, in: 20 })
	expect(trafficOf(w, "y")).toEqual({ out: 20, in: 10 })
	// three wires on top of each other: the first halfway, the others beside it
	const line = (_: number, share: number) => ({ x: 100, y: share * 200 })
	const labels = placeLabels(3, line, { w: 50, h: 16 }, [])
	expect(labels[0]).toEqual({ x: 100, y: 100 })
	expect(Math.abs((labels[1]?.y ?? 100) - 100)).toBeGreaterThanOrEqual(16)
	expect(new Set(labels.map((l) => l?.y)).size).toBe(3)
	expect(placeLabels(1, line, { w: 50, h: 16 }, [{ left: 0, right: 200, top: 0, bottom: 200 }])).toEqual([null])
})
