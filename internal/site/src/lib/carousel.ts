import { atom, onMount } from "nanostores"

/**
 * The widgets with something per site show one site at a time and move on together (fork
 * addition). The turn only counts up; each widget takes it modulo its number of sites.
 */
export const TURN_MS = 20_000
export const $turn = atom(0)

let since = Date.now()
let held = false

onMount($turn, () => {
	since = Date.now()
	const i = setInterval(() => {
		if (held) since += 500
		else if (Date.now() - since >= TURN_MS) showTurn($turn.get() + 1)
	}, 500)
	return () => clearInterval(i)
})

/** shows a site for a whole turn from now on */
export function showTurn(turn: number) {
	since = Date.now()
	$turn.set(turn)
}

/** it doesn't move on while the pointer is on it */
export function holdTurn(on: boolean) {
	held = on
}
