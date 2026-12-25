import { useStore } from "@nanostores/react"
import { atom } from "nanostores"
import { useLayoutEffect, useMemo, useRef, useState } from "react"
import { type Box, type Wire, type WireEnd, type WireKind, spread, toAccessPoint, wireKind, wirePath } from "@/lib/wires"
import { cn } from "@/lib/utils"

/**
 * The connections on the Buildings page (fork addition), drawn over the areas but under the
 * racks, like cables. The ones of the device under the mouse come to the front.
 */

/** the snmp_devices id under the mouse or the keyboard focus */
export const $wiredDevice = atom("")

const COLOR: Record<WireKind, string> = {
	loose: "stroke-violet-600 dark:stroke-violet-400",
	switches: "stroke-emerald-600 dark:stroke-emerald-400",
	told: "stroke-sky-600 dark:stroke-sky-400",
	mac: "stroke-amber-500 dark:stroke-amber-400",
}

interface Drawn {
	wire: Wire
	path: string
}

/** fills the element it is in, which holds the diagram */
export function BuildingWires({
	wires,
	shown,
	end,
}: {
	wires: Wire[]
	shown: (id: string) => boolean
	end: (id: string) => WireEnd
}) {
	const svg = useRef<SVGSVGElement>(null)
	const active = useStore($wiredDevice)
	const [boxes, setBoxes] = useState<Map<string, Box>>(new Map())
	const [size, setSize] = useState({ w: 0, h: 0 })

	// where everything is: again whenever something in the diagram moves or changes size
	useLayoutEffect(() => {
		const el = svg.current?.parentElement
		if (!el) return
		let frame = 0
		const measure = () => {
			const origin = el.getBoundingClientRect()
			const box = (e: Element): Box => {
				const r = e.getBoundingClientRect()
				return { left: r.left - origin.left, right: r.right - origin.left, top: r.top - origin.top, bottom: r.bottom - origin.top }
			}
			const next = new Map<string, Box>()
			// the header of a closed building stands in for the devices in it
			for (const e of el.querySelectorAll<HTMLElement>("[data-holds]")) {
				const b = box(e)
				for (const id of (e.dataset.holds ?? "").split(" ")) if (id) next.set(id, b)
			}
			for (const e of el.querySelectorAll<HTMLElement>("[data-device]")) next.set(e.dataset.device ?? "", box(e))
			setBoxes(next)
			setSize({ w: origin.width, h: origin.height })
		}
		const later = () => {
			cancelAnimationFrame(frame)
			frame = requestAnimationFrame(measure)
		}
		measure()
		const resized = new ResizeObserver(later)
		resized.observe(el)
		const changed = new MutationObserver((list) => {
			// not for the wires themselves
			if (list.some((m) => !(m.target instanceof SVGElement))) later()
		})
		changed.observe(el, { childList: true, subtree: true })
		return () => {
			cancelAnimationFrame(frame)
			resized.disconnect()
			changed.disconnect()
		}
	}, [])

	const drawn = useMemo(() => {
		const list = wires.filter((w) => {
			const [a, b] = [boxes.get(w.a), boxes.get(w.b)]
			return a && b && a !== b // not within a closed building
		})
		const ends = new Map<string, { at: number; y: number }[]>()
		list.forEach((w, i) => {
			for (const [id, other] of [[w.a, w.b], [w.b, w.a]])
				ends.set(id, [...(ends.get(id) ?? []), { at: i, y: (boxes.get(other) as Box).top }])
		})
		const starts = new Map<string, number>()
		for (const [id, e] of ends) {
			const b = boxes.get(id) as Box
			// the ones going up at the top, so they don't cross right away
			e.sort((p, q) => p.y - q.y || p.at - q.at)
			spread(e.length, b.top, b.bottom).forEach((y, i) => starts.set(`${id}|${e[i].at}`, y))
		}
		return list.map(
			(wire, i): Drawn => ({
				wire,
				path: wirePath(boxes.get(wire.a) as Box, boxes.get(wire.b) as Box, starts.get(`${wire.a}|${i}`) ?? 0, starts.get(`${wire.b}|${i}`) ?? 0),
			})
		)
	}, [wires, boxes])

	const mine = active ? drawn.filter((d) => d.wire.a === active || d.wire.b === active) : []
	const far = [...new Set(mine.map((d) => (d.wire.a === active ? d.wire.b : d.wire.a)))]
	const line = (d: Drawn, i: number, front: boolean) => {
		const [a, b] = [end(d.wire.a), end(d.wire.b)]
		const kind = wireKind(d.wire, a, b)
		const dotted = toAccessPoint(a, b)
		const width = (front ? 2.25 : 1.4) + (kind === "switches" ? 0.8 : 0) + (dotted ? 0.8 : 0)
		return (
			<path
				key={i}
				d={d.path}
				fill="none"
				strokeWidth={width}
				// no length and a round end make a dot
				strokeDasharray={dotted ? `0 ${width * 2.4}` : d.wire.near ? "6 5" : undefined}
				strokeLinecap="round"
				className={COLOR[kind]}
				opacity={front ? 1 : shown(d.wire.a) || shown(d.wire.b) ? (active ? 0.15 : 0.6) : 0.07}
			/>
		)
	}
	const layer = "pointer-events-none absolute inset-0"
	return (
		<>
			<svg ref={svg} className={cn(layer, "z-[1]")} width={size.w} height={size.h} aria-hidden>
				{drawn.map((d, i) => line(d, i, false))}
			</svg>
			{mine.length > 0 && (
				<svg className={cn(layer, "z-[3]")} width={size.w} height={size.h} aria-hidden>
					{mine.map((d, i) => line(d, i, true))}
					{far.map((id) => {
						const b = boxes.get(id) as Box
						return (
							<rect
								key={id}
								x={b.left - 1}
								y={b.top - 1}
								width={b.right - b.left + 2}
								height={b.bottom - b.top + 2}
								rx={5}
								fill="none"
								strokeWidth={2}
								className="stroke-foreground/70"
							/>
						)
					})}
				</svg>
			)}
		</>
	)
}
