/** The replay of the routes to a prefix in the BGP tool (fork addition), after RIPE's BGPlay. */

export interface PlayData {
	prefix: string
	start: number
	end: number
	names: Record<string, string>
	sources: { asn: number; rrc: string; ip: string }[]
	/** from the source to the origin */
	paths: number[][]
	/** source, path */
	initial: [number, number][]
	/** unix ms, source, path or -1 when it was withdrawn */
	events: [number, number, number][]
	cut?: boolean
	/** the prefix of each path, when several are put together */
	prefixes?: string[]
}

/** an internet exchange in a path has a number below zero, which is no AS number */
export const isExchange = (asn: number) => asn < 0

/** a source that got another route: from and to are paths, or -1 for none */
export interface Change {
	at: number
	source: number
	from: number
	to: number
}

export interface Edge {
	key: string
	from: number
	to: number
	/** how many sources send along it now */
	count: number
	/** the same per upstream, the network next to the origin */
	ups: Map<number, number>
}
export interface AsNode {
	asn: number
	/** how many sources go through it now */
	count: number
	/** where it is drawn, from -1 to 1 */
	x: number
	y: number
}

/** without the repeats that make a path longer on purpose */
export const withoutRepeats = (path: number[]) => path.filter((n, i) => i === 0 || n !== path[i - 1])

/** "SEACOM-AS SEACOM Limited, MU" is "SEACOM Limited" */
export function shortName(name?: string): string {
	if (!name) return ""
	const text = name.replace(/,\s*[A-Z]{2}$/, "").trim()
	const dash = /^(.*?)\s+-\s+(.+)$/.exec(text)
	if (dash) return dash[2].trim()
	const [, handle, rest] = /^(\S+)\s+(.+)$/.exec(text) ?? []
	// "SEACOM Limited" has no handle in front
	if (!rest || /[a-z]/.test(handle) || /^\(?(pty|ltd|limited|inc|llc|ag|gmbh|sa|bv|cc|plc|corp)\b/i.test(rest)) return text
	return rest
}

export class Replay {
	readonly data: PlayData
	/** without repeats */
	readonly paths: number[][]
	readonly changes: Change[] = []
	readonly origin: number
	readonly nodes = new Map<number, AsNode>()
	readonly edges = new Map<string, Edge>()
	/** the path of each source at this moment, -1 for none */
	readonly current: number[]
	/** updates that didn't change a path: only a community or the like */
	readonly same: number
	now: number
	/** the changes before this one are done */
	next = 0
	/** sources with a route at this moment */
	reached = 0

	constructor(data: PlayData) {
		this.data = data
		this.paths = data.paths.map(withoutRepeats)
		this.current = data.sources.map(() => -1)
		this.now = data.start
		const state = [...this.current]
		for (const [s, p] of data.initial) state[s] = p
		for (const [at, source, to] of data.events) {
			if (state[source] === to) continue
			this.changes.push({ at, source, from: state[source], to })
			state[source] = to
		}
		this.same = data.events.length - this.changes.length

		const weight = this.paths.map(() => 0.01)
		for (const [, p] of data.initial) weight[p]++
		const origins = new Map<number, number>()
		this.paths.forEach((path, i) => {
			const last = path[path.length - 1]
			origins.set(last, (origins.get(last) ?? 0) + weight[i])
			for (const [k, asn] of path.entries()) {
				if (!this.nodes.has(asn)) this.nodes.set(asn, { asn, count: 0, x: 0, y: 0 })
				if (k) this.edge(path[k - 1], asn)
			}
		})
		this.origin = [...origins].sort((a, b) => b[1] - a[1])[0]?.[0] ?? 0
		place(this.nodes, this.paths, weight, this.origin)
		this.seek(data.start)
	}

	private edge(from: number, to: number): Edge {
		const key = `${from}>${to}`
		let e = this.edges.get(key)
		if (!e) {
			e = { key, from, to, count: 0, ups: new Map() }
			this.edges.set(key, e)
		}
		return e
	}

	edgesOf(path: number): Edge[] {
		return path < 0 ? [] : this.paths[path].slice(1).map((asn, i) => this.edge(this.paths[path][i], asn))
	}

	/** the network that hands the traffic to the origin */
	upstreamOf(path: number): number | undefined {
		return path < 0 ? undefined : this.paths[path].slice(0, -1).reverse().find((n) => !isExchange(n))
	}

	private count(path: number, by: 1 | -1) {
		if (path < 0) return
		this.reached += by
		const up = this.upstreamOf(path)
		for (const asn of this.paths[path]) (this.nodes.get(asn) as AsNode).count += by
		for (const e of this.edgesOf(path)) {
			e.count += by
			if (up !== undefined) e.ups.set(up, (e.ups.get(up) ?? 0) + by)
		}
	}

	private set(source: number, path: number) {
		this.count(this.current[source], -1)
		this.count(path, 1)
		this.current[source] = path
	}

	/** goes to a moment, forwards or back */
	seek(at: number) {
		this.now = Math.min(this.data.end, Math.max(this.data.start, at))
		const state = this.data.sources.map(() => -1)
		for (const [s, p] of this.data.initial) state[s] = p
		this.next = 0
		while (this.next < this.changes.length && this.changes[this.next].at <= this.now) {
			state[this.changes[this.next].source] = this.changes[this.next].to
			this.next++
		}
		state.forEach((p, s) => p !== this.current[s] && this.set(s, p))
	}

	/**
	 * Goes on for so many ms of the day, but through no more changes than max: when a lot happens at
	 * once, the clock waits for it. Returns what changed.
	 */
	advance(ms: number, max: number): Change[] {
		const until = Math.min(this.data.end, this.now + ms)
		const from = this.next
		while (this.next < this.changes.length && this.changes[this.next].at <= until) {
			if (this.next - from >= max) {
				this.now = Math.max(this.now, this.changes[this.next - 1]?.at ?? this.now)
				return this.changes.slice(from, this.next)
			}
			const c = this.changes[this.next++]
			this.set(c.source, c.to)
		}
		this.now = until
		return this.changes.slice(from, this.next)
	}

	/** the upstreams and how many sources come in through each, the most first */
	upstreams(): { asn: number; count: number }[] {
		const n = new Map<number, number>()
		for (const p of this.current) {
			const up = this.upstreamOf(p)
			if (up !== undefined) n.set(up, (n.get(up) ?? 0) + 1)
		}
		return [...n].map(([asn, count]) => ({ asn, count })).sort((a, b) => b.count - a.count || a.asn - b.asn)
	}

	/** every network that was next to the origin during the day, the ones used most first */
	allUpstreams(): number[] {
		const n = new Map<number, number>()
		const add = (p: number, by: number) => {
			const up = this.upstreamOf(p)
			if (up !== undefined) n.set(up, (n.get(up) ?? 0) + by)
		}
		for (const [, p] of this.data.initial) add(p, 1)
		for (const c of this.changes) add(c.to, 0.001)
		return [...n].sort((a, b) => b[1] - a[1] || a[0] - b[0]).map(([asn]) => asn)
	}

	/** AS3741, or the name of an exchange */
	label(asn: number): string {
		return isExchange(asn) ? this.data.names[asn] : `AS${asn}`
	}

	name(asn: number): string {
		if (isExchange(asn)) return this.data.names[asn]
		return shortName(this.data.names[asn])
	}
}

/**
 * Puts the networks on rings. The middle is the first one from the origin that has several
 * neighbours, so that a network with one upstream isn't in the way of all the lines. Around it,
 * each branch gets room for what hangs on it, and the origin is on the right.
 */
function place(nodes: Map<number, AsNode>, paths: number[][], weight: number[], origin: number) {
	if (!nodes.size) return
	const links = new Map<number, Map<number, number>>()
	const link = (a: number, b: number, w: number) => {
		const m = links.get(a) ?? new Map<number, number>()
		links.set(a, m.set(b, (m.get(b) ?? 0) + w))
	}
	paths.forEach((path, i) => {
		for (let k = 1; k < path.length; k++) {
			link(path[k - 1], path[k], weight[i])
			link(path[k], path[k - 1], weight[i])
		}
	})
	const near = (n: number) => [...(links.get(n) ?? [])].sort((a, b) => b[1] - a[1] || a[0] - b[0])

	let middle = origin
	const passed = new Set([origin])
	for (let i = 0; i < 4; i++) {
		const further = near(middle).filter(([n]) => !passed.has(n))
		if (further.length >= 3 || !further.length) break
		// a second upstream that carries a good part keeps the origin in the middle
		if (further.length === 2 && further[1][1] > further[0][1] / 4) break
		middle = further[0][0]
		passed.add(middle)
	}

	const parent = new Map<number, number>([[middle, middle]])
	const rings = [[middle]]
	for (;;) {
		const ring: number[] = []
		// each hangs on the neighbour it has most to do with
		const best = new Map<number, [number, number]>()
		for (const n of rings[rings.length - 1])
			for (const [m, w] of near(n)) if (!parent.has(m) && w > (best.get(m)?.[1] ?? -1)) best.set(m, [n, w])
		for (const [m, [n]] of best) {
			parent.set(m, n)
			ring.push(m)
		}
		if (!ring.length) {
			const left = [...nodes.keys()].filter((n) => !parent.has(n)) // of another origin
			if (!left.length) break
			parent.set(left[0], middle)
			ring.push(left[0])
		}
		rings.push(ring)
	}
	const children = new Map<number, number[]>()
	const room = new Map<number, number>()
	for (const ring of [...rings].reverse())
		for (const n of ring) {
			const kids = children.get(n) ?? []
			const own = kids.reduce((sum, k) => sum + (room.get(k) as number), 0)
			room.set(n, Math.max(1, own, n === origin ? nodes.size / 14 : 0))
			if (n !== middle) children.set(parent.get(n) as number, [...(children.get(parent.get(n) as number) ?? []), n])
		}
	const angle = new Map<number, number>()
	const spread = (n: number, from: number, to: number) => {
		angle.set(n, (from + to) / 2)
		const kids = [...(children.get(n) ?? [])].sort((a, b) => (room.get(b) as number) - (room.get(a) as number) || a - b)
		const total = kids.reduce((sum, k) => sum + (room.get(k) as number), 0)
		// large and small in turn, so that the large branches aren't all on one side
		const order: number[] = []
		for (let i = 0, j = kids.length - 1; i <= j; i++, j--) {
			order.push(kids[i])
			if (i !== j) order.push(kids[j])
		}
		let at = from
		for (const k of order) {
			const part = ((to - from) * (room.get(k) as number)) / total
			spread(k, at, at + part)
			at += part
		}
	}
	spread(middle, 0, 2 * Math.PI)
	const turn = middle === origin ? 0 : -(angle.get(origin) as number)
	const depth = Math.max(1, rings.length - 1)
	rings.forEach((ring, r) => {
		const sorted = [...ring].sort((a, b) => (angle.get(a) as number) - (angle.get(b) as number))
		sorted.forEach((n, i) => {
			const node = nodes.get(n) as AsNode
			// a crowded ring is three rows deep
			const row = ring.length > 24 ? ((i % 3) - 1) * 0.28 : 0
			const far = r === 0 ? 0 : Math.min(1, Math.max(0.12, (r + row) / (depth + (ring.length > 24 ? 0.28 : 0))) ** 0.8)
			node.x = far * Math.cos((angle.get(n) as number) + turn)
			node.y = far * Math.sin((angle.get(n) as number) + turn)
		})
	})
}

export const BINS = 144
/** the changes per ten minutes: other routes, and withdrawals */
export function histogram(r: Replay): { moved: number; gone: number }[] {
	const bins = Array.from({ length: BINS }, () => ({ moved: 0, gone: 0 }))
	const span = Math.max(1, r.data.end - r.data.start)
	for (const c of r.changes) {
		const b = bins[Math.min(BINS - 1, Math.max(0, Math.floor(((c.at - r.data.start) / span) * BINS)))]
		if (c.to < 0) b.gone++
		else b.moved++
	}
	return bins
}

/**
 * Puts the replays of several prefixes with the same address in them together, the narrowest first:
 * a router sends to the narrowest one that it has a route to.
 */
export function combine(plays: PlayData[]): PlayData {
	if (plays.length < 2) return plays[0]
	const out: PlayData = {
		prefix: plays.map((p) => p.prefix).join(", "),
		start: Math.min(...plays.map((p) => p.start)),
		end: Math.max(...plays.map((p) => p.end)),
		names: Object.assign({}, ...plays.map((p) => p.names)),
		sources: [],
		paths: plays.flatMap((p) => p.paths),
		prefixes: plays.flatMap((p) => p.paths.map(() => p.prefix)),
		initial: [],
		events: [],
		cut: plays.some((p) => p.cut),
	}
	const places = new Map<string, number>()
	const has: number[][] = [] // per source, the path to each prefix
	const events: { at: number; source: number; play: number; path: number }[] = []
	let first = 0
	plays.forEach((p, play) => {
		const place = p.sources.map((s) => {
			const key = `${s.rrc} ${s.ip} ${s.asn}`
			let i = places.get(key)
			if (i === undefined) {
				i = out.sources.length
				places.set(key, i)
				out.sources.push(s)
				has.push(plays.map(() => -1))
			}
			return i
		})
		for (const [s, path] of p.initial) has[place[s]][play] = path + first
		for (const [at, s, path] of p.events) events.push({ at, source: place[s], play, path: path < 0 ? -1 : path + first })
		first += p.paths.length
	})
	const best = (s: number) => has[s].find((p) => p >= 0) ?? -1
	has.forEach((_, s) => best(s) >= 0 && out.initial.push([s, best(s)]))
	events.sort((a, b) => a.at - b.at) // it keeps the order of those at the same time
	for (const e of events) {
		has[e.source][e.play] = e.path
		out.events.push([e.at, e.source, best(e.source)])
	}
	return out
}

export interface Peer {
	asn: number
	transit?: boolean
	exchanges?: string[]
}
/** the neighbours of a network that belong together */
export interface PeerGroup {
	kind: "transit" | "exchange" | "other"
	/** of an exchange: NAPAfrica, for its sites in Johannesburg and Cape Town */
	name: string
	asns: Set<number>
}

export function peerGroups(peers: Peer[]): PeerGroup[] {
	const transit: PeerGroup = { kind: "transit", name: "", asns: new Set() }
	const other: PeerGroup = { kind: "other", name: "", asns: new Set() }
	const brand = (exchange: string) => exchange.split(/\s/)[0]
	const often = new Map<string, number>()
	const met = peers.map((p) => (p.transit ? [] : [...new Set(p.exchanges?.map(brand))]))
	for (const b of met.flat()) often.set(b, (often.get(b) ?? 0) + 1)
	const exchanges = new Map<string, PeerGroup>()
	peers.forEach((p, i) => {
		if (p.transit) return transit.asns.add(p.asn)
		// one that is met in several places counts for where most are met
		const [name] = met[i].sort((a, b) => (often.get(b) ?? 0) - (often.get(a) ?? 0) || a.localeCompare(b))
		if (!name) return other.asns.add(p.asn)
		const g = exchanges.get(name) ?? { kind: "exchange", name, asns: new Set() }
		exchanges.set(name, g)
		g.asns.add(p.asn)
	})
	return [transit, ...[...exchanges.values()].sort((a, b) => b.asns.size - a.asns.size || a.name.localeCompare(b.name)), other].filter((g) => g.asns.size)
}

/** puts the exchanges in the paths, between the origin and the neighbours that are met there */
export function withExchanges(data: PlayData, groups: PeerGroup[]): PlayData {
	const names = { ...data.names }
	const at = new Map<number, number>()
	groups
		.filter((g) => g.kind === "exchange")
		.forEach((g, i) => {
			names[-1 - i] = g.name
			for (const asn of g.asns) at.set(asn, -1 - i)
		})
	const paths = data.paths.map((path) => {
		const origin = path[path.length - 1]
		let next = path.length - 1
		while (next >= 0 && path[next] === origin) next--
		const exchange = at.get(path[next])
		return exchange === undefined ? path : [...path.slice(0, next + 1), exchange, ...path.slice(next + 1)]
	})
	return { ...data, names, paths }
}
