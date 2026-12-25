/** The colours and figures of the continuous ping (fork addition). */

export const MAX_PINGS = 1000
/** the first pings, whose average the others are compared with */
export const LEARN = 5
/** above the average: up to here light green, and up to here amber */
export const GREEN = 0.02
export const AMBER = 0.05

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

export function bandOf(v: number, i: number, base: { count: number; avg?: number }): Band {
	if (v < 0) return "lost"
	if (i < base.count || !base.avg) return "learn"
	const over = v / base.avg - 1 - 1e-9 // 1050 / 1000 - 1 is a hair over 0.05
	return over <= 0 ? "good" : over <= GREEN ? "near" : over <= AMBER ? "amber" : "red"
}

const between = (from: number, to: number, share: number) => from + (to - from) * Math.min(1, Math.max(0, share))

/** green, lighter towards 2%; amber, deeper towards 5%; red, darker up to half as slow again */
export function colorOf(v: number, i: number, base: { count: number; avg?: number }): string {
	const over = base.avg ? v / base.avg - 1 : 0
	switch (bandOf(v, i, base)) {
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
