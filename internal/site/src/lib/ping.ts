/** The colours and figures of the continuous ping (fork addition). */

export const MAX_PINGS = 1000
/** the first pings, whose average the others are compared with */
export const LEARN = 5
/** In percent above the average: where amber and red begin, and how much sooner per 100 ms of average. */
export interface PingLevels {
	amber: number
	red: number
	drop: number
}
export const DEFAULT_LEVELS: PingLevels = { amber: 4, red: 16, drop: 1 }
/** they don't drop below this, or any answer slower than the average would be red */
const LEAST = { amber: 1, red: 2 }

/** the levels for an average in microseconds: a percent of a long way is more time */
export function levelsFor(avg: number | undefined, l: PingLevels): PingLevels {
	const off = Math.floor((avg ?? 0) / 100_000) * l.drop
	const lower = (v: number, least: number) => Math.min(v, Math.max(least, Math.round((v - off) * 100) / 100))
	const amber = lower(l.amber, LEAST.amber)
	return { amber, red: Math.max(amber, lower(l.red, LEAST.red)), drop: l.drop }
}

export type Band = "learn" | "good" | "near" | "amber" | "red" | "lost"

export interface PingStats {
	sent: number
	answered: number
	loss: number
	last?: number
	avg?: number
	min?: number
	max?: number
	p95?: number
}

/**
 * The pings that set the average, and the average itself in microseconds. When none of the
 * first five is answered it takes the next five, and so on.
 */
export function baseline(results: number[]): { count: number; avg?: number } {
	for (let from = 0; ; from += LEARN) {
		const answered = results.slice(from, from + LEARN).filter((v) => v >= 0)
		const full = results.length >= from + LEARN
		if (!full || answered.length) {
			return { count: from + LEARN, avg: full ? answered.reduce((a, b) => a + b, 0) / answered.length : undefined }
		}
	}
}

/** levels are those for the average, from levelsFor */
export function bandOf(v: number, i: number, base: { count: number; avg?: number }, levels: PingLevels): Band {
	if (v < 0) return "lost"
	if (i < base.count || !base.avg) return "learn"
	const over = v / base.avg - 1 - 1e-9 // 1050 / 1000 - 1 is a hair over 0.05
	return over <= 0 ? "good" : over <= levels.amber / 100 ? "near" : over <= levels.red / 100 ? "amber" : "red"
}

const between = (from: number, to: number, share: number) => from + (to - from) * Math.min(1, Math.max(0, share))

/** green, lighter towards amber; amber, deeper towards red; red, darker up to half as slow again */
export function colorOf(v: number, i: number, base: { count: number; avg?: number }, levels: PingLevels): string {
	const GREEN = levels.amber / 100
	const AMBER = levels.red / 100
	const over = base.avg ? v / base.avg - 1 : 0
	switch (bandOf(v, i, base, levels)) {
		case "good":
			return "hsl(142 72% 36%)"
		case "near":
			return `hsl(${between(138, 120, over / GREEN).toFixed(0)} 62% ${between(50, 76, over / GREEN).toFixed(0)}%)`
		case "amber":
			return `hsl(${between(48, 30, (over - GREEN) / (AMBER - GREEN)).toFixed(0)} 95% ${between(60, 48, (over - GREEN) / (AMBER - GREEN)).toFixed(0)}%)`
		case "red":
			return `hsl(0 ${between(90, 78, (over - AMBER) / 0.45).toFixed(0)}% ${between(68, 36, (over - AMBER) / 0.45).toFixed(0)}%)`
		default:
			return "hsl(220 6% 55%)"
	}
}

export function pingStats(results: number[]): PingStats {
	const ok = results.filter((v) => v >= 0)
	const out: PingStats = { sent: results.length, answered: ok.length, loss: results.length ? ((results.length - ok.length) / results.length) * 100 : 0 }
	if (!ok.length) return out
	const sorted = [...ok].sort((a, b) => a - b)
	out.last = ok[ok.length - 1]
	out.avg = ok.reduce((a, b) => a + b, 0) / ok.length
	out.min = sorted[0]
	out.max = sorted[sorted.length - 1]
	// the time that 95 of 100 answers stay within
	out.p95 = sorted[Math.ceil(sorted.length * 0.95) - 1]
	return out
}
