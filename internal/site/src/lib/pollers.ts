import { useStore } from "@nanostores/react"
import { atom, onMount } from "nanostores"
import { pb } from "@/lib/api"

/** Which agent polls what (fork addition): the hub's /api/beszel/pollers */
interface Pollers {
	/** agents polling for a system that is down */
	standIns: { system: string; by: string; since: number }[]
	/** device on standby -> the system that polls it */
	standby: Record<string, string>
}

export const $pollers = atom<Pollers>({ standIns: [], standby: {} })

// loaded while something on the page uses it
onMount($pollers, () => {
	const load = () =>
		pb
			.send<Pollers>("/api/beszel/pollers", { requestKey: null })
			.then((p) => $pollers.set(p))
			.catch(() => {})
	load()
	const i = setInterval(load, 30_000)
	return () => clearInterval(i)
})

/** the system whose agent polls for the given one while it is down */
export function useStandIn(system: string) {
	return useStore($pollers).standIns.find((s) => s.system === system)?.by
}
