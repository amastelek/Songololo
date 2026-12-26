/** The routing table of a device (fork addition; agent/snmppoll/routes.go). */

export interface Route {
	dest: string
	via?: string
	if?: number
	ifName?: string
	type?: number
	proto?: number
	metric: number
	age?: number
}

/** IANAipRouteProtocol; what an administrator set comes as "netmgmt" */
const PROTOCOLS: Record<number, string> = {
	2: "Local", 3: "Static", 4: "ICMP", 5: "EGP", 6: "GGP", 7: "Hello", 8: "RIP", 9: "IS-IS", 10: "ES-IS", 11: "IGRP", 12: "BBN",
	13: "OSPF", 14: "BGP", 15: "IDPR", 16: "EIGRP", 17: "DVMRP", 18: "RPL", 19: "DHCP", 20: "TTDP",
}
export const protocolOf = (r: Route) => PROTOCOLS[r.proto ?? 0] ?? "Other"

interface Address {
	value: bigint
	bits: 32 | 128
}

/** an IP address as a number, undefined when it isn't one */
export function parseAddress(text: string): Address | undefined {
	const s = text.trim()
	const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(s)
	if (v4) {
		const p = v4.slice(1).map(Number)
		return p.every((n) => n < 256) ? { value: p.reduce((a, n) => a * 256n + BigInt(n), 0n), bits: 32 } : undefined
	}
	if (!s.includes(":") || !/^[0-9a-f:]+$/i.test(s)) return
	const halves = s.split("::")
	if (halves.length > 2) return
	const [head, tail] = halves.map((h) => (h ? h.split(":") : []))
	const missing = 8 - head.length - (tail?.length ?? 0)
	if (tail ? missing < 1 : missing !== 0) return
	const words = [...head, ...Array(tail ? missing : 0).fill("0"), ...(tail ?? [])]
	if (!words.every((w) => /^[0-9a-f]{1,4}$/i.test(w))) return
	return { value: words.reduce((a, w) => a * 65536n + BigInt(`0x${w}`), 0n), bits: 128 }
}

const lengthOf = (r: Route) => Number(r.dest.split("/")[1])

function covers(r: Route, a: Address) {
	const net = parseAddress(r.dest.split("/")[0])
	if (net?.bits !== a.bits) return false
	const shift = BigInt(a.bits - lengthOf(r))
	return net.value >> shift === a.value >> shift
}

/** the routes that an address falls under, the one the device takes first */
export function routesFor(routes: Route[], address: Address): Route[] {
	return routes.filter((r) => covers(r, address)).sort((a, b) => lengthOf(b) - lengthOf(a) || a.metric - b.metric)
}

/** the first ones are taken: as long a prefix, and as low a metric */
export function best(found: Route[]): Route[] {
	return found.filter((r) => lengthOf(r) === lengthOf(found[0]) && r.metric === found[0].metric)
}

/** every word has to be somewhere in the route */
export function filterRoutes(routes: Route[], text: string, nameOf: (ip: string) => string | undefined): Route[] {
	const words = text.toLowerCase().split(/\s+/).filter(Boolean)
	if (!words.length) return routes
	return routes.filter((r) => {
		const all = [r.dest, r.via, r.via && nameOf(r.via), r.ifName, protocolOf(r), lengthOf(r) === 0 && "default"].filter(Boolean).join(" ").toLowerCase()
		return words.every((w) => all.includes(w))
	})
}
