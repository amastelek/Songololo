import { useEffect, useRef } from "react"
import { type Change, type Edge, isExchange, type Replay } from "@/lib/bgp"

/** Draws the networks between RIPE's route collectors and a prefix, while the day goes by (fork addition). */

export const TRANSIT_COLORS = ["#3b82f6", "#a855f7", "#06b6d4"]
export const EXCHANGE_COLORS = ["#f59e0b", "#ec4899", "#84cc16"]
export const REST = "#8b93a1"
const LOST = "#ef4444"
const FOUND = "#22c55e"
/** how long a change is shown, ms */
const SHOW = 1500
const MAX_SHOWN = 80

export interface Player {
	playing: boolean
	/** times the usual speed, at which a quiet day takes 45 seconds */
	speed: number
}

export interface Props {
	replay: Replay
	player: React.RefObject<Player>
	/** of the networks next to the origin, and of the exchanges; the rest is grey */
	colors: Map<number, string>
	/** the ones that have their name written first */
	main: Set<number>
	/** a network of which only the routes are lit */
	lit?: number
	onHover: (asn?: number) => void
	/** the moment has changed; not more often than ten times a second */
	onTime: () => void
	/** every frame, for the cursor of the time line */
	onFrame: () => void
}

export function BgpGraph(props: Props) {
	const canvas = useRef<HTMLCanvasElement>(null)
	const latest = useRef(props)
	latest.current = props
	const { replay } = props

	// biome-ignore lint/correctness/useExhaustiveDependencies: the loop reads the newest props from the ref
	useEffect(() => {
		const el = canvas.current
		const g = el?.getContext("2d")
		if (!el || !g) return
		const effects: { change: Change; born: number }[] = []
		const usual = Math.max(1, (replay.data.end - replay.data.start) / 45_000)
		const perMs = Math.max(8, replay.changes.length / 45) / 1000
		let frame = 0
		let last = performance.now()
		let told = 0
		let owed = 0
		let lastNext = replay.next
		let pointer: { x: number; y: number } | undefined
		let hovered: number | undefined
		let width = 0
		let height = 0

		const X = (x: number) => width / 2 + x * (width / 2 - Math.min(90, width * 0.12))
		const Y = (y: number) => height / 2 + y * (height / 2 - 26)
		const radius = (count: number) => 2.2 + 9 * Math.sqrt(count / Math.max(1, replay.current.length))
		const colorOf = (e: Edge) => {
			let most = 0
			let up: number | undefined
			for (const [asn, n] of e.ups) if (n > most) [most, up] = [n, asn]
			return (up !== undefined && latest.current.colors.get(up)) || REST
		}
		/** lines bend a little to the middle */
		const line = (from: number, to: number, part = 1) => {
			const a = replay.nodes.get(from)
			const b = replay.nodes.get(to)
			if (!a || !b) return
			const [x0, y0, x2, y2] = [X(a.x), Y(a.y), X(b.x), Y(b.y)]
			const x1 = (x0 + x2) / 2 + (width / 2 - (x0 + x2) / 2) * 0.12
			const y1 = (y0 + y2) / 2 + (height / 2 - (y0 + y2) / 2) * 0.12
			g.beginPath()
			g.moveTo(x0, y0)
			if (part >= 1) g.quadraticCurveTo(x1, y1, x2, y2)
			else {
				const u = 1 - part
				g.quadraticCurveTo(x0 * u + x1 * part, y0 * u + y1 * part, x0 * u * u + 2 * x1 * u * part + x2 * part * part, y0 * u * u + 2 * y1 * u * part + y2 * part * part)
			}
			g.stroke()
		}

		function draw(time: number) {
			const css = getComputedStyle(el as HTMLElement)
			const ink = css.color
			const paper = css.getPropertyValue("--card") || "#fff"
			const ratio = devicePixelRatio || 1
			if (el && (el.width !== Math.round(width * ratio) || el.height !== Math.round(height * ratio))) {
				el.width = Math.round(width * ratio)
				el.height = Math.round(height * ratio)
			}
			if (!g) return
			g.setTransform(ratio, 0, 0, ratio, 0, 0)
			g.clearRect(0, 0, width, height)
			g.lineCap = "round"

			const lit = hovered ?? latest.current.lit
			let litEdges: Set<string> | undefined
			const litNodes = new Set<number>()
			if (lit !== undefined) {
				litEdges = new Set()
				for (const p of new Set(replay.current)) {
					if (p < 0 || !replay.paths[p].includes(lit)) continue
					for (const e of replay.edgesOf(p)) litEdges.add(e.key)
					for (const n of replay.paths[p]) litNodes.add(n)
				}
				litNodes.add(lit)
			}
			const total = Math.max(1, replay.current.length)
			const thick = (e: Edge) => 0.7 + 7 * Math.sqrt(e.count / total)
			for (const e of replay.edges.values()) {
				if (!e.count) {
					// used at another time of the day
					g.globalAlpha = 0.1
					g.strokeStyle = REST
					g.lineWidth = 0.6
					line(e.from, e.to)
					continue
				}
				g.strokeStyle = colorOf(e)
				g.lineWidth = thick(e)
				g.globalAlpha = litEdges ? (litEdges.has(e.key) ? 0.85 : 0.06) : 0.38
				line(e.from, e.to)
			}
			// what is under way to the prefix
			g.setLineDash([1.5, 15])
			g.lineDashOffset = -((time / 45) % 16.5)
			for (const e of replay.edges.values()) {
				if (!e.count || (litEdges && !litEdges.has(e.key))) continue
				g.strokeStyle = ink
				g.globalAlpha = 0.55
				g.lineWidth = Math.min(3, 1 + thick(e) / 3)
				line(e.from, e.to)
			}
			g.setLineDash([])

			while (effects.length && time - effects[0].born > SHOW) effects.shift()
			for (const { change, born } of effects) {
				const age = Math.max(0, (time - born) / SHOW)
				g.lineWidth = 2.4
				g.strokeStyle = LOST
				g.globalAlpha = 0.8 * (1 - age) ** 2
				for (const e of replay.edgesOf(change.from)) line(e.from, e.to)
				const path = replay.edgesOf(change.to)
				g.strokeStyle = FOUND
				g.globalAlpha = Math.min(1, 2.5 * (1 - age))
				const along = Math.min(1, age * 2) * path.length
				path.forEach((e, i) => along > i && line(e.from, e.to, Math.min(1, along - i)))
				const n = replay.nodes.get(replay.paths[change.to < 0 ? change.from : change.to]?.[0])
				if (n) {
					g.strokeStyle = change.to < 0 ? LOST : FOUND
					g.globalAlpha = 1 - age
					g.lineWidth = 2
					g.beginPath()
					g.arc(X(n.x), Y(n.y), radius(n.count) + 3 + age * 16, 0, 7)
					g.stroke()
				}
			}

			const list = [...replay.nodes.values()].sort((a, b) => a.count - b.count)
			for (const n of list) {
				const main = n.asn === replay.origin
				g.globalAlpha = (n.count ? 1 : 0.3) * (lit !== undefined && !litNodes.has(n.asn) ? 0.2 : 1)
				g.beginPath()
				if (isExchange(n.asn)) g.roundRect(X(n.x) - 9, Y(n.y) - 9, 18, 18, 4)
				else g.arc(X(n.x), Y(n.y), main ? 11 : radius(n.count), 0, 7)
				g.fillStyle = main ? FOUND : (latest.current.colors.get(n.asn) ?? (n.count ? REST : "transparent"))
				g.fill()
				g.lineWidth = main ? 3 : 1
				g.strokeStyle = n.count || main ? paper : REST
				g.stroke()
			}

			// names, the important ones first, where there is room
			g.font = "500 11.5px Inter, system-ui, sans-serif"
			g.textAlign = "center"
			const taken: [number, number, number, number][] = []
			const wanted = list.reverse().sort((a, b) => rank(b.asn, lit) - rank(a.asn, lit))
			let named = 0
			for (const n of wanted) {
				const special = rank(n.asn, lit) > 0
				if (!special && ((n.count < Math.max(2, total * 0.02) && !(latest.current.colors.has(n.asn) && n.count)) || named > 34)) continue
				if (lit !== undefined && !litNodes.has(n.asn)) continue
				const name = replay.name(n.asn)
				const text = isExchange(n.asn) ? name : special ? `AS${n.asn}${name ? ` ${name.slice(0, 26)}` : ""}` : name.slice(0, 18) || `AS${n.asn}`
				const w = g.measureText(text).width + 6
				const r = n.asn === replay.origin || isExchange(n.asn) ? 11 : radius(n.count)
				const x = Math.min(width - w / 2, Math.max(w / 2, X(n.x)))
				const spots = [Y(n.y) - r - 5, Y(n.y) + r + 13]
				const y = spots.find((s) => s > 10 && s < height - 2 && !taken.some(([l, t, rr, b]) => x - w / 2 < rr && x + w / 2 > l && s - 11 < b && s + 3 > t))
				if (y === undefined) continue
				taken.push([x - w / 2, y - 11, x + w / 2, y + 3])
				named++
				g.globalAlpha = 0.9
				g.lineWidth = 3.5
				g.strokeStyle = paper
				g.strokeText(text, x, y)
				g.globalAlpha = special ? 1 : 0.8
				g.fillStyle = ink
				g.fillText(text, x, y)
			}
			g.globalAlpha = 1
		}
		const rank = (asn: number, lit?: number) => (asn === lit ? 3 : asn === replay.origin ? 2 : latest.current.main.has(asn) ? 1 : 0)

		const loop = (time: number) => {
			frame = requestAnimationFrame(loop)
			const passed = Math.min(100, time - last)
			last = time
			if (!el.offsetParent) return // on another tab
			const box = el.getBoundingClientRect()
			width = box.width
			height = box.height
			const { player, onTime, onFrame, onHover } = latest.current
			const p = player.current
			// a jump: what was shown is of another moment
			if (replay.next !== lastNext) effects.length = 0
			if (p.playing) {
				owed = Math.min(400, owed + passed * perMs * p.speed)
				const may = Math.floor(owed)
				const done = replay.advance(passed * usual * p.speed, may)
				owed -= done.length
				if (done.length === 0) owed = Math.min(owed, 2)
				for (const change of done.slice(-MAX_SHOWN)) effects.push({ change, born: time })
				if (effects.length > MAX_SHOWN) effects.splice(0, effects.length - MAX_SHOWN)
				if (replay.now >= replay.data.end) p.playing = false
			}
			lastNext = replay.next
			let over: number | undefined
			if (pointer) {
				let near = 14
				for (const n of replay.nodes.values()) {
					const d = Math.hypot(X(n.x) - pointer.x, Y(n.y) - pointer.y) - (n.asn === replay.origin || isExchange(n.asn) ? 11 : radius(n.count)) / 2
					if (d < near) [near, over] = [d, n.asn]
				}
			}
			if (over !== hovered) {
				hovered = over
				onHover(over)
			}
			draw(time)
			onFrame()
			if (time - told > 100) {
				told = time
				onTime()
			}
		}
		const move = (e: PointerEvent) => {
			const box = el.getBoundingClientRect()
			pointer = { x: e.clientX - box.left, y: e.clientY - box.top }
		}
		const leave = () => {
			pointer = undefined
		}
		el.addEventListener("pointermove", move)
		el.addEventListener("pointerdown", move)
		el.addEventListener("pointerleave", leave)
		frame = requestAnimationFrame(loop)
		return () => {
			cancelAnimationFrame(frame)
			el.removeEventListener("pointermove", move)
			el.removeEventListener("pointerdown", move)
			el.removeEventListener("pointerleave", leave)
		}
	}, [replay])

	return <canvas ref={canvas} className="block h-[34rem] max-h-[70vh] w-full text-foreground" aria-hidden />
}
