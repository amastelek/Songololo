import { atom } from "nanostores"

/**
 * Radio in the background (fork addition). The browser plays the station's own stream; the hub has
 * no part in it. The settings are kept per browser, so a screen on the wall can be silent while
 * a laptop with the same login plays.
 */

export interface Station {
	name: string
	page: string
	/** tried in turn */
	streams: string[]
}

export const STATIONS: Record<string, Station> = {
	hot1027: {
		name: "Hot 102.7FM",
		page: "https://hot1027.co.za/listen-live-stream/",
		streams: ["https://edge.iono.fm/xice/57_medium.aac", "https://edge.iono.fm/xice/57_high.aac", "https://edge.iono.fm/xice/57_low.aac"],
	},
	radio702: {
		name: "Radio 702",
		page: "https://www.radio-south-africa.co.za/radio-702",
		streams: [
			"https://playerservices.streamtheworld.com/api/livestream-redirect/FM702.mp3",
			"https://playerservices.streamtheworld.com/api/livestream-redirect/FM702AAC.aac",
		],
	},
}
export const DEFAULT_STATION = "hot1027"

export interface RadioSettings {
	on: boolean
	station: string
	/** 0 to 100 */
	volume: number
}

/** off: not wanted; paused: by the button, or as another tab plays; waiting: for a first click, which browsers ask for */
export type RadioState = "off" | "paused" | "waiting" | "connecting" | "playing" | "failed"

const KEY = "songololo-radio"

export function readSettings(text: string | null | undefined): RadioSettings {
	let v: Partial<RadioSettings> = {}
	try {
		v = JSON.parse(text ?? "{}") ?? {}
	} catch {}
	const volume = Number(v.volume ?? 50)
	return {
		on: v.on === true,
		station: v.station && Object.hasOwn(STATIONS, v.station) ? v.station : DEFAULT_STATION,
		volume: Number.isFinite(volume) ? Math.min(100, Math.max(0, volume)) : 50,
	}
}

/** seconds until the next try: every stream at once, and then less and less often */
export function retryAfter(failures: number, streams: number) {
	const rounds = Math.floor(failures / streams)
	return rounds === 0 ? 0.5 : Math.min(60, 5 * 2 ** (rounds - 1))
}

function stored() {
	try {
		return readSettings(localStorage.getItem(KEY))
	} catch {
		return readSettings(null)
	}
}

export const $radio = atom<RadioSettings>(stored())
export const $radioState = atom<RadioState>("off")

let audio: HTMLAudioElement | undefined
let timer: ReturnType<typeof setTimeout> | undefined
let failures = 0
let channel: BroadcastChannel | undefined

function silence(state: RadioState) {
	clearTimeout(timer)
	stopWaiting()
	if (audio) {
		const old = audio
		audio = undefined
		old.pause()
		old.removeAttribute("src") // ends the download of the stream
		old.load()
	}
	$radioState.set(state)
}

function startOnClick(e: Event) {
	if (e.target instanceof Element && e.target.closest("[data-radio]")) return // its button does it
	stopWaiting()
	if ($radioState.get() === "waiting") connect()
}
function stopWaiting() {
	document.removeEventListener("pointerdown", startOnClick, true)
	document.removeEventListener("keydown", startOnClick, true)
}

function connect() {
	silence("connecting")
	const { station, volume } = $radio.get()
	const { streams } = STATIONS[station]
	const a = new Audio()
	audio = a
	a.preload = "none"
	a.volume = volume / 100
	const lost = () => {
		if (audio !== a) return
		const wait = retryAfter(failures++, streams.length)
		silence(failures >= streams.length ? "failed" : "connecting")
		timer = setTimeout(connect, wait * 1000)
	}
	a.addEventListener("playing", () => {
		if (audio !== a) return
		clearTimeout(timer)
		failures = 0
		$radioState.set("playing")
		channel?.postMessage("playing") // one tab is enough
	})
	a.addEventListener("error", lost)
	a.addEventListener("ended", lost)
	a.addEventListener("waiting", () => {
		if (audio !== a) return
		clearTimeout(timer)
		timer = setTimeout(lost, 20_000) // it doesn't come back by itself
	})
	timer = setTimeout(lost, 20_000)
	a.src = streams[failures % streams.length]
	a.play().catch((e: DOMException) => {
		if (audio !== a || e.name !== "NotAllowedError") return // the rest comes as an error of the element
		silence("waiting")
		document.addEventListener("pointerdown", startOnClick, true)
		document.addEventListener("keydown", startOnClick, true)
	})
}

export function playRadio() {
	failures = 0
	connect()
}

/** the button in the menu bar: for now, without changing the setting */
export function toggleRadio() {
	const state = $radioState.get()
	if (state === "paused" || state === "failed" || state === "waiting") playRadio()
	else silence("paused")
}

function apply(next: RadioSettings, before: RadioSettings) {
	$radio.set(next)
	if (audio) audio.volume = next.volume / 100
	if (!next.on) {
		silence("off")
	} else if (!before.on || next.station !== before.station) {
		playRadio()
	}
}

export function setRadio(change: Partial<RadioSettings>) {
	const before = $radio.get()
	const next = { ...before, ...change }
	try {
		localStorage.setItem(KEY, JSON.stringify(next))
	} catch {}
	apply(next, before)
}

let begun = false
export function beginRadio() {
	if (begun) return
	begun = true
	try {
		channel = new BroadcastChannel(KEY)
		channel.onmessage = () => audio && silence("paused")
	} catch {}
	// another tab changed the settings: it is the one that plays
	window.addEventListener("storage", (e) => {
		if (e.key !== KEY) return
		const next = readSettings(e.newValue)
		$radio.set(next)
		if (audio) audio.volume = next.volume / 100
		if (!next.on) silence("off")
		else if ($radioState.get() === "off") silence("paused")
	})
	if ($radio.get().on) playRadio()
}

export function endRadio() {
	silence("off")
	begun = false
	channel?.close()
	channel = undefined
}
