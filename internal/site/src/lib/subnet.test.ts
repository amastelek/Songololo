import { expect, test } from "bun:test"
import {
	coverOf, countText, factsOf, formatNet, formatValue, joinColumns, joinParts, kindOf, type Net, parseInput, parseNeeds, planHosts, prefixForHosts,
	rangeToNets, reverseZones, splitEven, splitPart, summarise,
} from "./subnet"

const net = (text: string): Net => {
	const p = parseInput(text)
	if (p?.kind !== "net") throw new Error(text)
	return { bits: p.address.bits, prefix: p.prefix ?? 0, value: (p.address.value >> BigInt(p.address.bits - (p.prefix ?? 0))) << BigInt(p.address.bits - (p.prefix ?? 0)) }
}
const nets = (list: Net[]) => list.map(formatNet)
const read = (text: string) => {
	const p = parseInput(text)
	if (!p) return
	return p.kind === "net" ? `${formatValue(p.address.value, p.address.bits)}/${p.prefix ?? "?"}` : nets(p.nets).join(" ")
}

test("reads what people type", () => {
	for (const [text, want] of [
		["10.10.1.40/22", "10.10.1.40/22"], [" 10.10.1.40 / 22 ", "10.10.1.40/22"], ["10.10.1.40", "10.10.1.40/?"], ["10.10.1.40 255.255.252.0", "10.10.1.40/22"],
		["10.10.1.40/255.255.252.0", "10.10.1.40/22"], ["10.10.1.40 0.0.3.255", "10.10.1.40/22"], ["10.10.1.40 22", "10.10.1.40/22"], ["10/8", "10.0.0.0/8"],
		["172.16/12", "172.16.0.0/12"], ["0.0.0.0/0", "0.0.0.0/0"], ["2001:db8::1/64", "2001:db8::1/64"], ["fe80::1", "fe80::1/?"],
		["10.0.0.0/24, 10.0.1.0/24", "10.0.0.0/23"], ["10.0.0.0/24 10.0.1.0/24", "10.0.0.0/23"], ["10.0.0.0/24\n10.0.5.0/24", "10.0.0.0/24 10.0.5.0/24"],
		["10.0.0.10-10.0.0.20", "10.0.0.10/31 10.0.0.12/30 10.0.0.16/30 10.0.0.20/32"], ["10.0.0.0 - 255", "10.0.0.0/24"], ["10.0.0.1, 10.0.0.2-3", "10.0.0.1/32 10.0.0.2/31"],
	]) expect([text, read(text)]).toEqual([text, want])
	for (const bad of ["", "x", "10.0.0.0/33", "10.0.0.256/24", "10.0.0.0 255.0.255.0", "10.0.0.9-10.0.0.1", "10.0.0.0/24, ::1", "10.0.0.0/24, what", "2001:db8::/129", "10.1", "24"]) expect([bad, parseInput(bad)]).toEqual([bad, undefined])
})

test("facts", () => {
	const f = (text: string) => {
		const n = net(text)
		const x = factsOf(n)
		return [formatValue(x.first, n.bits), formatValue(x.last, n.bits), x.broadcast === undefined ? "" : formatValue(x.broadcast, n.bits), countText(x.usable)]
	}
	expect(f("10.10.1.40/22")).toEqual(["10.10.0.1", "10.10.3.254", "10.10.3.255", (1022).toLocaleString()])
	expect(f("10.0.0.0/31")).toEqual(["10.0.0.0", "10.0.0.1", "", "2"])
	expect(f("10.0.0.7/32")).toEqual(["10.0.0.7", "10.0.0.7", "", "1"])
	expect(f("0.0.0.0/0")[2]).toBe("255.255.255.255")
	expect(f("2001:db8::/64")).toEqual(["2001:db8::", "2001:db8::ffff:ffff:ffff:ffff", "", "2^64"])
})

test("IPv6 is written short", () => {
	for (const x of ["::", "::1", "1::", "2001:db8::1:0:0:1", "2001:0:0:1::1", "1:2:3:4:5:6:7:8", "2001:db8:0:1:1:1:1:1"]) expect(read(x)).toBe(`${x}/?`)
})

test("what kind of network", () => {
	expect(["10.1.0.0/16", "8.8.8.0/24", "100.70.0.0/16", "192.0.0.0/8", "172.32.0.0/16", "172.16.0.0/11", "0.0.0.0/0", "2a00::/32", "fd00::/8", "239.0.0.0/8"].map((x) => kindOf(net(x)))).toEqual([
		"Private (RFC 1918)", "Public", "Carrier-grade NAT (RFC 6598)", "Mixed", "Public", "Mixed", "Mixed", "Global unicast", "Unique local (RFC 4193)", "Multicast",
	])
})

test("reverse DNS", () => {
	expect(reverseZones(net("10.10.0.0/22"))).toEqual({ first: "0.10.10.in-addr.arpa", count: 4 })
	expect(reverseZones(net("10.0.0.0/8"))).toEqual({ first: "10.in-addr.arpa", count: 1 })
	expect(reverseZones(net("2001:db8::/32"))).toEqual({ first: "8.b.d.0.1.0.0.2.ip6.arpa", count: 1 })
	expect(reverseZones(net("10.0.0.128/25")).first).toBe("128.0.0.10.in-addr.arpa")
})

test("summarise", () => {
	const s = (...x: string[]) => nets(summarise(x.map(net)))
	expect(s("10.0.1.0/24", "10.0.0.0/24", "10.0.2.0/23")).toEqual(["10.0.0.0/22"])
	expect(s("10.0.1.0/24", "10.0.2.0/24")).toEqual(["10.0.1.0/24", "10.0.2.0/24"])
	expect(s("10.0.0.0/16", "10.0.5.0/24", "10.0.0.0/16")).toEqual(["10.0.0.0/16"])
	expect(s("0.0.0.0/1", "128.0.0.0/1")).toEqual(["0.0.0.0/0"])
	expect(formatNet(coverOf(["10.0.1.0/24", "10.0.2.0/24"].map(net)))).toBe("10.0.0.0/22")
	expect(nets(rangeToNets(0n, 2n ** 32n - 1n, 32))).toEqual(["0.0.0.0/0"])
})

test("a plan is split and joined", () => {
	const root = net("10.0.0.0/24")
	let p = splitPart([{ net: root, name: "all" }], root)
	p = splitPart(p, p[1].net)
	expect(nets(p.map((x) => x.net))).toEqual(["10.0.0.0/25", "10.0.0.128/26", "10.0.0.192/26"])
	const c = joinColumns(p, root)
	expect(c.prefixes).toEqual([25, 24])
	expect(c.rows.map((r) => r.map((x) => (x ? `${formatNet(x.net)}x${x.rows}` : x === null ? "-" : "|")))).toEqual([
		["-", "10.0.0.0/24x3"], ["10.0.0.128/25x2", "|"], ["|", "|"],
	])
	expect(nets(joinParts(p, net("10.0.0.128/25")).map((x) => x.net))).toEqual(["10.0.0.0/25", "10.0.0.128/25"])
	expect(joinParts(p, root)).toEqual([{ net: root, name: "all" }])
	expect(splitEven(root, 26)).toHaveLength(4)
	expect(splitEven(net("10.0.0.0/8"), 30)).toHaveLength(1024)
	expect(splitPart([{ net: net("10.0.0.1/32"), name: "" }], net("10.0.0.1/32"))).toHaveLength(1)
})

test("a plan for hosts", () => {
	expect(parseNeeds("Office 120\nCameras: 200, WAN link 2 hosts\nnothing\n50")).toEqual([
		{ name: "Office", hosts: 120 }, { name: "Cameras", hosts: 200 }, { name: "WAN link", hosts: 2 }, { name: "", hosts: 50 },
	])
	expect([1, 2, 3, 6, 7, 254, 255].map((h) => prefixForHosts(h, 32))).toEqual([30, 30, 29, 29, 28, 24, 23])
	const plan = planHosts(net("10.0.0.0/23"), parseNeeds("Office 120, Cameras 200, WAN 2"))
	expect(plan?.map((x) => `${formatNet(x.net)} ${x.name}`.trim())).toEqual([
		"10.0.0.0/24 Cameras", "10.0.1.0/25 Office", "10.0.1.128/30 WAN", "10.0.1.132/30", "10.0.1.136/29", "10.0.1.144/28", "10.0.1.160/27", "10.0.1.192/26",
	])
	expect(planHosts(net("10.0.0.0/24"), parseNeeds("A 200, B 100"))).toBeUndefined()
	expect(planHosts(net("10.0.0.0/30"), parseNeeds("A 2"))).toHaveLength(1)
})
