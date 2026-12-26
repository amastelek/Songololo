/** The traceroutes of the Network tools app (fork addition), without anything of React. */

export const MAX_TARGETS = 3
/** points of a hop's sparkline */
const KEEP = 60

export interface TraceHost {
	ip: string
	name?: string
}
/** a hop as an agent reports it, for a few rounds */
export interface TraceHop {
	ttl: number
	hosts: TraceHost[]
	sent: number
	recv: number
	last: number
	avg: number
	best: number
	worst: number
	jitter: number
}
export interface TraceResult {
	target: string
	ip: string
	hops: TraceHop[]
	reached: boolean
}
/** a hop over all the rounds so far; series has the average of each report, null when all were lost */
export interface Hop extends TraceHop {
	series: (number | null)[]
	/** the answers that the jitter is of */
	jitterOf: number
}
export interface Trace {
	target: string
	ip: string
	reached: boolean
	hops: Hop[]
}

/** "a, b , a" -> the different targets */
export function parseTargets(text: string) {
	return [
		...new Set(
			text
				.split(/[\s,;]+/)
				.map((s) => s.trim())
				.filter(Boolean)
		),
	]
}

/** trippy counts a lost probe as one of 0 ms for the jitter, so only a report without loss has it right */
const steady = (h: TraceHop) => (h.recv && h.recv === h.sent ? h.recv : 0)

/** adds a report to what there is; a target that now has another address starts again */
export function addReport(trace: Trace | undefined, r: TraceResult): Trace {
	const old = trace?.ip === r.ip ? trace.hops : []
	const hops: Hop[] = []
	const n = Math.max(old.length, r.hops.length)
	for (let i = 0; i < n; i++) {
		const a = old[i]
		const b = r.hops[i]
		if (!b) {
			// beyond the target now, or not reported: nothing was sent there
			hops.push(a)
			continue
		}
		const point = b.recv ? b.avg : null
		if (!a) {
			hops.push({ ...b, series: [point], jitterOf: steady(b) })
			continue
		}
		const recv = a.recv + b.recv
		// the address that answered last goes first
		const hosts = [...b.hosts, ...a.hosts.filter((h) => !b.hosts.some((x) => x.ip === h.ip))]
		hops.push({
			ttl: b.ttl,
			hosts,
			sent: a.sent + b.sent,
			recv,
			last: b.recv ? b.last : a.last,
			avg: recv ? (a.avg * a.recv + b.avg * b.recv) / recv : 0,
			jitter: a.jitterOf + steady(b) ? (a.jitter * a.jitterOf + b.jitter * steady(b)) / (a.jitterOf + steady(b)) : 0,
			jitterOf: a.jitterOf + steady(b),
			best: !a.recv ? b.best : b.recv ? Math.min(a.best, b.best) : a.best,
			worst: Math.max(a.worst, b.worst),
			series: [...a.series, point].slice(-KEEP),
		})
	}
	return { target: r.target, ip: r.ip, reached: r.reached || (old.length > 0 && !!trace?.reached), hops }
}

/**
 * The hops worth showing: up to the target, or else up to the last that answered and one
 * more, as the probes went on for a while without an answer. A router that can't deliver to
 * the target says so for every probe after it: it is one hop.
 */
export function shownHops(t: Trace): Hop[] {
	const at = t.hops.findIndex((h) => h.hosts.some((x) => x.ip === t.ip))
	if (at >= 0) return t.hops.slice(0, at + 1)
	let last = t.hops.length - 1
	while (last >= 0 && !t.hops[last].recv) last--
	const ip = t.hops[last]?.hosts[0]?.ip
	let first = last
	for (let i = last - 1; i >= 0; i--) {
		if (!t.hops[i].recv) continue
		if (t.hops[i].hosts[0]?.ip !== ip) break
		first = i
	}
	return first < last ? t.hops.slice(0, first + 1) : t.hops.slice(0, last + 2)
}

export const lossOf = (h: TraceHop) => (h.sent ? ((h.sent - h.recv) / h.sent) * 100 : 0)

/**
 * The loss of a hop that also shows further on, in percent. Many routers answer only some
 * traceroute probes but forward everything: what gets through behind them wasn't lost there.
 */
export function realLoss(hops: Hop[], i: number): number {
	let loss = 100
	for (const h of hops.slice(i)) if (h.recv) loss = Math.min(loss, lossOf(h))
	return loss
}

export type Health = "good" | "warn" | "bad" | "unknown"

export function healthOf(hops: Hop[], i: number): Health {
	if (!hops[i].recv) return "unknown"
	const loss = realLoss(hops, i)
	return loss >= 10 ? "bad" : loss > 0 ? "warn" : "good"
}

export function formatMs(v: number) {
	return v < 10 ? v.toFixed(2) : v < 100 ? v.toFixed(1) : v.toFixed(0)
}

// ---------------------------------------------------------------- the picture

export interface GraphNode {
	key: string
	/** 0 is the agent */
	col: number
	/** in lanes, one per target */
	y: number
	/** which traces go through it, and the index of the hop in each */
	via: { trace: number; hop: number }[]
	ip?: string
	/** the end of a trace that didn't reach its target */
	missing?: boolean
}
export interface GraphEdge {
	from: string
	to: string
	trace: number
}

/** Draws the traces as one tree: a hop that several of them share is one node. */
export function traceGraph(traces: Trace[]) {
	const paths = traces.map((t) => {
		const keys: string[] = []
		let before = "agent"
		for (const [i, h] of shownHops(t).entries()) {
			// a hop that doesn't answer is taken to be the same one behind the same hop
			before = h.recv ? `${i + 1}|${h.hosts[0]?.ip}` : `${i + 1}|?${before}`
			keys.push(before)
		}
		return keys
	})
	// traces that part late lie next to each other
	const order = traces.map((_, i) => i).sort((a, b) => (paths[a].join() < paths[b].join() ? -1 : paths[a].join() > paths[b].join() ? 1 : a - b))
	const lane: number[] = []
	for (const [pos, i] of order.entries()) lane[i] = pos

	const nodes = new Map<string, GraphNode>()
	const edges: GraphEdge[] = []
	nodes.set("agent", { key: "agent", col: 0, y: 0, via: traces.map((_, trace) => ({ trace, hop: -1 })) })
	for (const [trace, keys] of paths.entries()) {
		let from = "agent"
		for (const [hop, key] of keys.entries()) {
			const node = nodes.get(key)
			if (node) node.via.push({ trace, hop })
			else {
				const h = shownHops(traces[trace])[hop]
				nodes.set(key, { key, col: hop + 1, y: 0, via: [{ trace, hop }], ip: h.recv ? h.hosts[0]?.ip : undefined })
			}
			edges.push({ from, to: key, trace })
			from = key
		}
		if (keys.length && !traces[trace].reached) {
			const key = `end|${trace}`
			nodes.set(key, { key, col: keys.length + 1, y: 0, via: [{ trace, hop: -1 }], missing: true })
			edges.push({ from, to: key, trace })
		}
	}
	for (const n of nodes.values()) n.y = n.via.reduce((sum, v) => sum + lane[v.trace], 0) / n.via.length
	// a hop between the lanes of its traces can be in the lane of another: then it goes to one of its own
	for (const n of nodes.values()) {
		const beside = [...nodes.values()].filter((o) => o !== n && o.col === n.col)
		if (n.via.length > 1 && beside.some((o) => Math.abs(o.y - n.y) < 0.9)) {
			n.y = n.via.map((v) => lane[v.trace]).find((l) => beside.every((o) => Math.abs(o.y - l) >= 0.9)) ?? n.y
		}
	}
	return { nodes: [...nodes.values()], edges, cols: Math.max(1, ...[...nodes.values()].map((n) => n.col)) + 1, lanes: traces.length }
}

/** a wire from the agent straight to a target, above or below the picture */
export interface Rail {
	trace: number
	/** key of the target's node */
	to: string
	top: boolean
	/** 0 is the outermost */
	row: number
	/** place beside the others where they leave the agent */
	side: number
	/** other hops are straight above or below the target */
	around: boolean
}

/** for every trace with an answer, from the target or else from a hop before it; each on the side where it crosses the least */
export function traceRails(graph: ReturnType<typeof traceGraph>, traces: Trace[]): Rail[] {
	const ends = traces.flatMap((t, trace) => {
		const hops = shownHops(t)
		if (!t.reached) {
			const node = graph.nodes.find((n) => n.key === `end|${trace}`)
			return node && hops.some((h) => h.recv) ? [{ trace, node }] : []
		}
		const hop = hops.length - 1
		const node = graph.nodes.find((n) => n.via.some((v) => v.trace === trace && v.hop === hop))
		return node && hop >= 0 ? [{ trace, node }] : []
	})
	const list = ends.map(({ trace, node }) => {
		// what is in the way: hops, and the name of a target that ends a little before
		const cross = (up: boolean) =>
			graph.nodes.filter((n) => {
				if (up ? n.y >= node.y : n.y <= node.y) return false
				const isEnd = n.missing || ends.some((e) => e.node === n)
				return n.col === node.col || (isEnd && n.col < node.col && n.col >= node.col - 2)
			}).length
		const top = cross(true) !== cross(false) ? cross(true) < cross(false) : node.y <= (graph.lanes - 1) / 2
		const around = graph.nodes.some((n) => n !== node && n.col === node.col && (top ? n.y < node.y : n.y > node.y))
		return { trace, to: node.key, top, col: node.col, around }
	})
	return [true, false].flatMap((top) =>
		// the longest goes around the others
		list
			.filter((r) => r.top === top)
			.sort((a, b) => b.col - a.col || a.trace - b.trace)
			.map((r, row) => ({ trace: r.trace, to: r.to, top, row, side: row, around: r.around }))
	)
}
