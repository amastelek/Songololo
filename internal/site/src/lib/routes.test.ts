import { expect, test } from "bun:test"
import { best, filterRoutes, parseAddress, protocolOf, type Route, routesFor } from "./routes"

const table: Route[] = [
	{ dest: "0.0.0.0/0", via: "10.0.0.1", ifName: "wan", metric: 0, proto: 3 },
	{ dest: "10.1.0.0/16", via: "10.0.0.2", ifName: "lan", metric: 5, proto: 13 },
	{ dest: "10.1.2.0/24", via: "10.0.0.3", ifName: "lan", metric: 9, proto: 14 },
	{ dest: "10.1.2.0/24", via: "10.0.0.4", ifName: "lan", metric: 1, proto: 14 },
	{ dest: "10.1.2.0/24", via: "10.0.0.5", ifName: "lan", metric: 1, proto: 14 },
	{ dest: "2001:db8::/32", ifName: "lan", metric: 0 },
]
const lookup = (ip: string) => {
	const a = parseAddress(ip)
	return a ? routesFor(table, a).map((r) => r.via ?? r.dest) : undefined
}

test("addresses", () => {
	expect(parseAddress("10.0.0.1")).toEqual({ value: 167772161n, bits: 32 })
	expect(parseAddress("::1")).toEqual({ value: 1n, bits: 128 })
	expect(parseAddress("2001:db8::")?.value).toBe(0x20010db8n << 96n)
	for (const bad of ["", "10.0.0", "10.0.0.256", "1::2::3", "1:2:3", "lan", "10.0.0.0/8", "::12345"]) expect(parseAddress(bad)).toBeUndefined()
})

test("the longest prefix wins, then the lowest metric", () => {
	expect(lookup("10.1.2.9")).toEqual(["10.0.0.4", "10.0.0.5", "10.0.0.3", "10.0.0.2", "10.0.0.1"])
	expect(lookup("10.1.9.9")).toEqual(["10.0.0.2", "10.0.0.1"])
	expect(lookup("8.8.8.8")).toEqual(["10.0.0.1"])
	expect(lookup("2001:db8:5::1")).toEqual(["2001:db8::/32"])
	expect(lookup("2002::1")).toEqual([])
	const a = parseAddress("10.1.2.9")
	expect(a && best(routesFor(table, a)).map((r) => r.via)).toEqual(["10.0.0.4", "10.0.0.5"])
	expect(best([])).toEqual([])
})

test("filter", () => {
	const name = (ip: string) => (ip === "10.0.0.2" ? "Core-SW" : undefined)
	const n = (text: string) => filterRoutes(table, text, name).length
	expect([n(""), n("bgp"), n("core"), n("lan 10.1"), n("default"), n("10.1.2.0/24 0.4"), n("nothing")]).toEqual([6, 3, 1, 4, 1, 1, 0])
	expect(protocolOf({ dest: "", metric: 0 })).toBe("Other")
})
