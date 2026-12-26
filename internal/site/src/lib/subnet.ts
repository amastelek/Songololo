import { parseAddress } from "@/lib/routes"

/** The arithmetic of the subnet calculator (fork addition), for IPv4 and IPv6 alike. */

export type Bits = 32 | 128
export interface Address {
	value: bigint
	bits: Bits
}
/** a network: value has no host bits */
export interface Net extends Address {
	prefix: number
}

const all = (bits: number) => (1n << BigInt(bits)) - 1n
/** how many addresses a prefix has */
export const sizeOf = (n: { bits: Bits; prefix: number }) => 1n << BigInt(n.bits - n.prefix)
export const maskValue = (prefix: number, bits: Bits) => all(bits) ^ all(bits - prefix)
export const lastOf = (n: Net) => n.value + sizeOf(n) - 1n

export function netOf(a: Address, prefix: number): Net {
	return { bits: a.bits, prefix, value: a.value & maskValue(prefix, a.bits) }
}

export function formatValue(value: bigint, bits: Bits): string {
	if (bits === 32) return [24n, 16n, 8n, 0n].map((s) => (value >> s) & 255n).join(".")
	const words = Array.from({ length: 8 }, (_, i) => Number((value >> BigInt(112 - i * 16)) & 0xffffn))
	// the longest run of zeros goes, the first if there are two (RFC 5952)
	let at = -1
	let long = 1
	for (let i = 0; i < 8; i++) {
		let n = 0
		while (i + n < 8 && words[i + n] === 0) n++
		if (n > long) [at, long] = [i, n]
	}
	const hex = (w: number[]) => w.map((x) => x.toString(16)).join(":")
	return at < 0 ? hex(words) : `${hex(words.slice(0, at))}::${hex(words.slice(at + long))}`
}
export const formatNet = (n: Net) => `${formatValue(n.value, n.bits)}/${n.prefix}`

export const contains = (outer: Net, inner: Net) => outer.bits === inner.bits && inner.prefix >= outer.prefix && netOf(inner, outer.prefix).value === outer.value
export const sameNet = (a: Net, b: Net) => a.bits === b.bits && a.prefix === b.prefix && a.value === b.value

/** 255.255.252.0 or 0.0.3.255 as a prefix length */
export function prefixOfMask(value: bigint): number | undefined {
	for (let p = 0; p <= 32; p++) if (maskValue(p, 32) === value) return p
	for (let p = 1; p < 32; p++) if (all(32 - p) === value) return p // a wildcard mask
}

/** an address, or the beginning of an IPv4 one: 10.20 is 10.20.0.0 */
function address(text: string, short: boolean): Address | undefined {
	const full = parseAddress(text)
	if (full || !short || !/^\d{1,3}(\.\d{1,3}){0,2}\.?$/.test(text)) return full
	const parts = text.replace(/\.$/, "").split(".")
	return parseAddress([...parts, "0", "0", "0"].slice(0, 4).join("."))
}

export type Parsed =
	| { kind: "net"; address: Address; prefix?: number }
	/** several networks, or a range, and the fewest networks that make them up */
	| { kind: "many"; nets: Net[]; cover: Net; range?: [Address, Address]; count: number }

function one(text: string): { address: Address; prefix?: number } | undefined {
	const m = /^(\S+?)\s*(?:\/\s*|\s+)(\S+)$/.exec(text)
	if (!m) {
		const a = address(text, false)
		return a && { address: a }
	}
	const a = address(m[1], true)
	if (!a) return
	if (/^\d{1,3}$/.test(m[2])) {
		const prefix = Number(m[2])
		return prefix <= a.bits ? { address: a, prefix } : undefined
	}
	const mask = a.bits === 32 ? parseAddress(m[2]) : undefined
	const prefix = mask?.bits === 32 ? prefixOfMask(mask.value) : undefined
	return prefix === undefined ? undefined : { address: a, prefix }
}

/**
 * Reads what people type: 10.1.2.3/22, 10.1.2.3 255.255.252.0, a wildcard mask, 10.20/16, an
 * address alone, a range with a dash, or several of these with commas, spaces or on lines.
 */
export function parseInput(text: string): Parsed | undefined {
	const s = text.trim().replace(/\s+/g, " ")
	if (!s) return
	const single = one(s)
	if (single) return { kind: "net", ...single }
	const range = /^(\S+?)\s*(?:-|–|to)\s*(\S+)$/i.exec(s)
	if (range) {
		const from = parseAddress(range[1])
		// 10.0.0.10-50 is short for 10.0.0.10-10.0.0.50
		const to = parseAddress(range[2]) ?? (from?.bits === 32 && /^\d{1,3}$/.test(range[2]) ? parseAddress(range[1].replace(/\d+$/, range[2])) : undefined)
		if (!from || !to || from.bits !== to.bits || from.value > to.value) return
		const nets = rangeToNets(from.value, to.value, from.bits)
		return { kind: "many", nets, cover: coverOf(nets), range: [from, to], count: 1 }
	}
	// 10.0.0.0 255.0.255.0 is a mask with holes, not two addresses
	if (/^\S+ (255|0)(\.\d+){3}$/.test(s)) return
	const parts = text.split(/[,;\n]+|\s+(?=\S*[.:]\S*\/)|\s+(?=\S+$)/).map((x) => x.trim()).filter(Boolean)
	if (parts.length < 2) return
	const nets: Net[] = []
	for (const p of parts) {
		const x = parseInput(p)
		if (!x) return
		if (x.kind === "net") nets.push(netOf(x.address, x.prefix ?? x.address.bits))
		else nets.push(...x.nets)
	}
	if (nets.some((n) => n.bits !== nets[0].bits)) return
	const fewest = summarise(nets)
	return { kind: "many", nets: fewest, cover: coverOf(fewest), count: parts.length }
}

/** the fewest networks that are exactly the addresses from the one to the other */
export function rangeToNets(from: bigint, to: bigint, bits: Bits): Net[] {
	const out: Net[] = []
	while (from <= to) {
		let host = 0
		while (host < bits && (from & all(host + 1)) === 0n && from + all(host + 1) <= to) host++
		out.push({ value: from, bits, prefix: bits - host })
		from += 1n << BigInt(host)
	}
	return out
}

const byPlace = (a: Net, b: Net) => (a.value < b.value ? -1 : a.value > b.value ? 1 : a.prefix - b.prefix)

/** the same addresses in as few networks as possible */
export function summarise(nets: Net[]): Net[] {
	const out: Net[] = []
	for (const n of [...nets].sort(byPlace)) {
		let cur = n
		if (out.length && contains(out[out.length - 1], cur)) continue
		for (;;) {
			const before = out[out.length - 1]
			if (!before || before.prefix !== cur.prefix || cur.prefix === 0 || !sameNet(netOf(before, cur.prefix - 1), netOf(cur, cur.prefix - 1))) break
			out.pop()
			cur = netOf(cur, cur.prefix - 1)
		}
		out.push(cur)
	}
	return out
}

/** the smallest network with all of them in it */
export function coverOf(nets: Net[]): Net {
	let c = nets[0]
	while (!nets.every((n) => contains(c, n))) c = netOf(c, c.prefix - 1)
	return c
}

export interface Facts {
	first: bigint
	last: bigint
	/** undefined where there is none: IPv6, /31 and /32 */
	broadcast?: bigint
	usable: bigint
}
export function factsOf(n: Net): Facts {
	const size = sizeOf(n)
	const end = lastOf(n)
	// a /31 is a link with two hosts (RFC 3021)
	if (n.bits === 128 || size <= 2n) return { first: n.value, last: end, usable: size }
	return { first: n.value + 1n, last: end - 1n, broadcast: end, usable: size - 2n }
}

/** well-known blocks, the smallest first where they overlap */
const BLOCKS: [string, string][] = [
	["255.255.255.255/32", "Broadcast"],
	["192.0.2.0/24", "Documentation (RFC 5737)"],
	["198.51.100.0/24", "Documentation (RFC 5737)"],
	["203.0.113.0/24", "Documentation (RFC 5737)"],
	["192.168.0.0/16", "Private (RFC 1918)"],
	["169.254.0.0/16", "Link-local (APIPA)"],
	["198.18.0.0/15", "Benchmarking (RFC 2544)"],
	["172.16.0.0/12", "Private (RFC 1918)"],
	["100.64.0.0/10", "Carrier-grade NAT (RFC 6598)"],
	["10.0.0.0/8", "Private (RFC 1918)"],
	["127.0.0.0/8", "Loopback"],
	["0.0.0.0/8", "This network"],
	["224.0.0.0/4", "Multicast"],
	["240.0.0.0/4", "Reserved"],
	["::1/128", "Loopback"],
	["::/128", "Unspecified"],
	["2001:db8::/32", "Documentation (RFC 3849)"],
	["64:ff9b::/96", "NAT64 (RFC 6052)"],
	["2002::/16", "6to4 (RFC 3056)"],
	["fe80::/10", "Link-local"],
	["fc00::/7", "Unique local (RFC 4193)"],
	["ff00::/8", "Multicast"],
	["2000::/3", "Global unicast"],
]
export function kindOf(n: Net): string {
	for (const [text, name] of BLOCKS) {
		const [a, p] = text.split("/")
		const block = netOf(parseAddress(a) as Address, Number(p))
		if (contains(block, n)) return name
		if (contains(n, block) && n.prefix < block.prefix) return "Mixed"
	}
	return n.bits === 32 ? "Public" : "Reserved"
}

/** the zones for reverse DNS: whole octets, or nibbles for IPv6 */
export function reverseZones(n: Net): { first: string; count: number } {
	const step = n.bits === 32 ? 8 : 4
	const whole = Math.min(n.bits, Math.ceil(n.prefix / step) * step)
	const parts = Array.from({ length: whole / step }, (_, i) => ((n.value >> BigInt(n.bits - (i + 1) * step)) & BigInt((1 << step) - 1)).toString(step === 8 ? 10 : 16))
	return { first: `${parts.reverse().join(".")}${parts.length ? "." : ""}${n.bits === 32 ? "in-addr" : "ip6"}.arpa`, count: 2 ** (whole - n.prefix) }
}

// ---- a plan: the parts of a network, side by side

export interface Part {
	net: Net
	name: string
	/** what was asked for, when it was made from a list of hosts */
	hosts?: number
	/** what a plan for hosts has left over */
	free?: boolean
}

export const MAX_PARTS = 1024

export const halves = (n: Net): [Net, Net] => {
	const a = netOf(n, n.prefix + 1)
	return [a, { ...a, value: a.value + sizeOf(a) }]
}

export function splitPart(parts: Part[], net: Net): Part[] {
	if (net.prefix >= net.bits) return parts
	return parts.flatMap((p) => {
		if (!sameNet(p.net, net)) return [p]
		const [a, b] = halves(net)
		return [
			{ net: a, name: p.name },
			{ net: b, name: "" },
		]
	})
}

/** all that is in it becomes one part again */
export function joinParts(parts: Part[], into: Net): Part[] {
	const out: Part[] = []
	for (const p of parts) {
		const last = out[out.length - 1]
		if (!contains(into, p.net)) out.push(p)
		else if (last && sameNet(last.net, into)) last.name ||= p.name
		else out.push({ net: into, name: p.name })
	}
	return out
}

export function splitEven(net: Net, prefix: number): Part[] {
	const count = 2 ** (prefix - net.prefix)
	const size = 1n << BigInt(net.bits - prefix)
	return Array.from({ length: Math.min(count, MAX_PARTS) }, (_, i) => ({ net: { ...net, prefix, value: net.value + BigInt(i) * size }, name: "" }))
}

/** "Office 120" per line or comma: a name and how many hosts */
export function parseNeeds(text: string): { name: string; hosts: number }[] {
	return text
		.split(/[\n,;]+/)
		.map((l) => /^\s*(.*?)[\s:=]*(\d+)\s*(?:hosts?)?\s*$/i.exec(l))
		.filter((m): m is RegExpExecArray => !!m && Number(m[2]) > 0)
		.map((m) => ({ name: m[1].trim(), hosts: Number(m[2]) }))
}

/** the smallest network with room for that many hosts */
export function prefixForHosts(hosts: number, bits: Bits): number {
	const need = BigInt(hosts) + (bits === 32 ? 2n : 0n)
	let host = bits === 32 ? 2 : 0
	while (1n << BigInt(host) < need) host++
	return bits - host
}

/** places the largest first, which leaves no gaps, and says what is left; undefined when it doesn't fit */
export function planHosts(net: Net, needs: { name: string; hosts: number }[]): Part[] | undefined {
	const parts: Part[] = []
	let at = net.value
	const sorted = needs.map((n) => ({ ...n, prefix: prefixForHosts(n.hosts, net.bits) })).sort((a, b) => a.prefix - b.prefix)
	for (const n of sorted) {
		const part = { bits: net.bits, prefix: n.prefix, value: at }
		if (n.prefix < net.prefix || lastOf(part) > lastOf(net)) return
		parts.push({ net: part, name: n.name, hosts: n.hosts })
		at += sizeOf(part)
	}
	if (at <= lastOf(net)) parts.push(...rangeToNets(at, lastOf(net), net.bits).map((n) => ({ net: n, name: "", free: true })))
	return parts
}

export interface Cell {
	net: Net
	/** how many parts it goes over */
	rows: number
}
/** the networks that the parts were split from: per row the ones that begin there, the smallest first */
export function joinColumns(parts: Part[], root: Net): { prefixes: number[]; rows: (Cell | null | undefined)[][] } {
	const deepest = Math.max(...parts.map((p) => p.net.prefix))
	const prefixes: number[] = []
	for (let p = deepest - 1; p >= root.prefix; p--) if (parts.some((x) => x.net.prefix > p)) prefixes.push(p)
	const rows = parts.map((part, i) =>
		prefixes.map((prefix) => {
			if (part.net.prefix <= prefix) return null // a part that is larger: nothing here
			const net = netOf(part.net, prefix)
			if (i > 0 && contains(net, parts[i - 1].net)) return undefined // goes on from the row above
			let n = 1
			while (i + n < parts.length && contains(net, parts[i + n].net)) n++
			return { net, rows: n }
		})
	)
	return { prefixes, rows }
}

/** 1 234 567, and large ones as a power of two as well */
export function countText(n: bigint): string {
	if (n < 1n << 53n) return Number(n).toLocaleString()
	return `2^${n.toString(2).length - 1}`
}
