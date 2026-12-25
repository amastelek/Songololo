import { expect, test } from "bun:test"
import { spread, toAccessPoint, type Wire, wireKind, wirePath, wiresOf } from "./wires"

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
