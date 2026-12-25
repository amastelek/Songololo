/** a connection between two polled devices (internal/hub/netnodes/wires.go); a and b are snmp_devices ids */
export interface Wire {
	a: string
	b: string
	aPort?: string
	bPort?: string
	how: "lldp" | "cdp" | "mac"
	/** something that isn't polled can be in between */
	near?: boolean
	/** bytes per second from a to b and back, when one of the ends counts them */
	ab?: number
	ba?: number
	/** bits per second */
	speed?: number
}

export interface Box {
	left: number
	right: number
	top: number
	bottom: number
}

/** the other ends of a device's wires, seen from the device */
export function wiresOf(id: string, wires: Wire[]) {
	return wires.flatMap((w) =>
		w.a === id
			? [{ to: w.b, port: w.aPort, toPort: w.bPort, how: w.how, near: w.near }]
			: w.b === id
				? [{ to: w.a, port: w.bPort, toPort: w.aPort, how: w.how, near: w.near }]
				: []
	)
}

/**
 * The course of a wire: from side to side when the boxes are next to each other, else both
 * from the right with a loop, as cables run down the side of a rack.
 */
export function wirePath(a: Box, b: Box, ay: number, by: number): string {
	const r = (n: number) => Math.round(n * 10) / 10
	if (a.left < b.right && b.left < a.right) {
		const out = 22 + Math.min(46, Math.abs(ay - by) * 0.12)
		const x = Math.max(a.right, b.right) + out
		return `M${r(a.right)} ${r(ay)}C${r(x)} ${r(ay)} ${r(x)} ${r(by)} ${r(b.right)} ${r(by)}`
	}
	const [from, fy, to, ty] = a.left < b.left ? [a.right, ay, b.left, by] : [b.right, by, a.left, ay]
	const bend = Math.max(24, (to - from) * 0.45)
	return `M${r(from)} ${r(fy)}C${r(from + bend)} ${r(fy)} ${r(to - bend)} ${r(ty)} ${r(to)} ${r(ty)}`
}

/** where on a box each of its wires begins, spread out so they don't lie on top of each other */
export function spread(count: number, top: number, bottom: number): number[] {
	const mid = (top + bottom) / 2
	const step = count > 1 ? Math.min(3, (bottom - top - 6) / (count - 1)) : 0
	return Array.from({ length: count }, (_, i) => mid + (i - (count - 1) / 2) * step)
}

/** what decides the colour of a wire, the first that applies */
export type WireKind = "loose" | "switches" | "told" | "mac"

/** the ends as they are on the page: their category, and whether they have a place */
export type WireEnd = { category: string; placed: boolean } | undefined

export function wireKind(w: Wire, a: WireEnd, b: WireEnd): WireKind {
	if (!a?.placed || !b?.placed) return "loose"
	if (a.category === "switch" && b.category === "switch") return "switches"
	return w.how === "mac" ? "mac" : "told"
}

export const toAccessPoint = (a: WireEnd, b: WireEnd) => a?.category === "ap" || b?.category === "ap"

/** the traffic of a wire as seen from one of its ends */
export function trafficOf(w: Wire, id: string) {
	return w.a === id ? { out: w.ab, in: w.ba } : { out: w.ba, in: w.ab }
}

const overlap = (a: Box, b: Box) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom

/**
 * Puts a label on each wire: halfway, or else as near to it as there is room, so that the
 * labels don't cover each other. point gives the place at a share (0 to 1) of a wire.
 */
export function placeLabels(count: number, point: (wire: number, share: number) => { x: number; y: number }, size: { w: number; h: number }, avoid: Box[]) {
	const taken = [...avoid]
	const at = (i: number, share: number): Box & { x: number; y: number } => {
		const { x, y } = point(i, share) // of an SVG point, which can't be spread
		return { x, y, left: x - size.w / 2, right: x + size.w / 2, top: y - size.h / 2, bottom: y + size.h / 2 }
	}
	return Array.from({ length: count }, (_, i) => {
		for (let away = 0; away <= 0.42; away += 0.03) {
			for (const share of away ? [0.5 - away, 0.5 + away] : [0.5]) {
				const box = at(i, share)
				if (!taken.some((t) => overlap(t, box))) {
					taken.push(box)
					return { x: box.x, y: box.y }
				}
			}
		}
		return null // no room: better none than a heap
	})
}
