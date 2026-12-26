/**
 * The Nodes ticker (fork addition). A day of events takes many minutes to go by, so what has just
 * happened comes again after every few of the older ones.
 */

const FRESH = 15 * 60_000
const MOST = 5
const EVERY = 5

export function repeatFresh<E extends { at: number }>(events: E[], now: number): E[] {
	const fresh = events.filter((e) => now - e.at < FRESH).slice(0, MOST)
	const rest = events.slice(fresh.length) // they are sorted, the newest first
	if (!fresh.length || rest.length <= EVERY) return events
	const out = [...fresh]
	rest.forEach((e, i) => {
		out.push(e)
		if ((i + 1) % EVERY === 0 && i + 1 < rest.length) out.push(...fresh)
	})
	return out
}
