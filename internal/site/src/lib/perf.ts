/** The figures of the performance test (fork addition). */

export interface Point {
	/** bytes since the start */
	bytes: number
	/** seconds since the start */
	at: number
	/** the rate over the last half second */
	mbps?: number
}

export const mbpsOf = (bytes: number, seconds: number) => (seconds > 0 ? (bytes * 8) / 1e6 / seconds : 0)

/** the rate is of the last half second: a tenth would only show how the browser hands things over */
export function pushPoint(points: Point[], p: Point): Point[] {
	const before = [{ bytes: 0, at: 0 }, ...points].reverse()
	const from = before.find((q) => p.at - q.at >= 0.5) ?? before[before.length - 1]
	return [...points, { ...p, mbps: Math.max(0, mbpsOf(p.bytes - from.bytes, p.at - from.at)) }]
}

export function rateText(mbps: number) {
	if (mbps >= 1000) return { value: (mbps / 1000).toFixed(2), unit: "Gbps" }
	return { value: mbps >= 100 ? mbps.toFixed(0) : mbps.toFixed(1), unit: "Mbps" }
}

/** the end of a scale: 1, 2, 2.5 or 5 and zeros */
export function niceMax(v: number) {
	if (v <= 0) return 100
	const unit = 10 ** Math.floor(Math.log10(v))
	return (([1, 2, 2.5, 5].find((n) => v <= n * unit) ?? 10) as number) * unit
}

/** 0 to 1, for 1 Mbps to 10 Gbps */
export const gaugeShare = (mbps: number) => Math.min(1, Math.max(0, Math.log10(Math.max(mbps, 1)) / 4))

export function chartPath(points: Point[], x: (s: number) => number, y: (v: number) => number) {
	if (points.length < 2) return { line: "", area: "" }
	const at = points.map((p) => `${x(p.at).toFixed(1)},${y(p.mbps ?? 0).toFixed(1)}`)
	const line = `M${at.join("L")}`
	return { line, area: `${line}L${x(points[points.length - 1].at).toFixed(1)},${y(0).toFixed(1)}L${x(points[0].at).toFixed(1)},${y(0).toFixed(1)}Z` }
}
