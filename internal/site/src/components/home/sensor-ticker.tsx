import { useEffect, useRef, useState } from "react"
import { pb } from "@/lib/api"
import type { SnmpNodeRecord } from "@/types"

interface Tick {
	key: string
	text: string
	v: number
	dir: 0 | 1 | -1 // 0 = unchanged (circle), 1 = up, -1 = down
	at: number
}

// categories the ticker watches: power, cooling and environmental/health sensors
const WATCH = new Set(["power", "cooling", "health"])
const ARROW_TTL = 10 * 60_000 // revert an arrow back to a circle after 10 minutes

/** numeric readings of a node, keyed by category+label */
function readings(n: SnmpNodeRecord): { key: string; label: string; v: number; u: string }[] {
	const out: { key: string; label: string; v: number; u: string }[] = []
	for (const mt of n.metrics ?? []) {
		if (WATCH.has(mt.c) && typeof mt.v === "number") out.push({ key: `${n.id}:${mt.c}:${mt.l}`, label: mt.l, v: mt.v, u: mt.u ?? "" })
	}
	for (const mr of n.meters ?? []) {
		if (typeof mr.w === "number") out.push({ key: `${n.id}:power:${mr.n}`, label: mr.n, v: mr.w, u: "W" })
	}
	// also surface headline temp/power for cooling/power/env nodes that don't emit a metrics array
	const dt = n.devType
	if (dt === "cooling" || dt === "sensor" || dt === "pdu" || dt === "power" || dt === "ups" || dt === "meter") {
		if (typeof n.summary?.temp === "number" && !out.some((r) => /temp/i.test(r.label))) out.push({ key: `${n.id}:sum:temp`, label: "Temp", v: n.summary.temp, u: "°C" })
		if (typeof n.summary?.power === "number" && !out.some((r) => r.u === "W")) out.push({ key: `${n.id}:sum:power`, label: "Power", v: n.summary.power, u: "W" })
	}
	return out
}

/**
 * Scrolling ticker of power/cooling/environmental sensor readings (fork addition). Every
 * reading shows with a circle; when a reading changes between polls it flips to an up/down
 * arrow for a few minutes, then settles back to a circle.
 */
export function SensorTicker() {
	const [ticks, setTicks] = useState<Tick[]>([])
	const map = useRef<Map<string, Tick>>(new Map())

	useEffect(() => {
		let unsub: (() => void) | undefined
		const nameOf = new Map<string, string>()

		const apply = (n: SnmpNodeRecord) => {
			nameOf.set(n.id, n.name)
			for (const r of readings(n)) {
				const prev = map.current.get(r.key)
				let dir: 0 | 1 | -1 = prev?.dir ?? 0
				let at = prev?.at ?? Date.now()
				if (prev && prev.v !== r.v) {
					dir = r.v > prev.v ? 1 : -1
					at = Date.now()
				}
				map.current.set(r.key, { key: r.key, text: `${n.name} · ${r.label} ${r.v}${r.u ? ` ${r.u}` : ""}`, v: r.v, dir, at })
			}
		}

		const refresh = () => {
			const now = Date.now()
			const arr = [...map.current.values()].map((t) => (t.dir !== 0 && now - t.at > ARROW_TTL ? { ...t, dir: 0 as const } : t))
			for (const t of arr) map.current.set(t.key, t)
			// changed readings first, then alphabetical
			arr.sort((a, b) => (b.dir !== 0 ? 1 : 0) - (a.dir !== 0 ? 1 : 0) || a.text.localeCompare(b.text))
			setTicks(arr)
		}

		pb.collection<SnmpNodeRecord>("snmp_nodes")
			.getFullList({ fields: "id,name,metrics,meters,summary,devType", requestKey: "ticker-seed" })
			.then((nodes) => {
				for (const n of nodes) apply(n)
				refresh()
			})
			.catch(() => {})
		pb.collection<SnmpNodeRecord>("snmp_nodes")
			.subscribe("*", (e) => {
				apply(e.record)
				refresh()
			})
			.then((u) => {
				unsub = u
			})
		const i = setInterval(refresh, 60_000)
		return () => {
			unsub?.()
			clearInterval(i)
		}
	}, [])

	if (ticks.length === 0) return null

	const items = [...ticks, ...ticks] // duplicate for a seamless loop
	const seconds = Math.max(25, ticks.length * 4)

	return (
		<div className="mb-4 rounded-lg border bg-card overflow-hidden">
			<div className="flex items-stretch">
				<div className="flex items-center gap-1.5 px-3 py-2 bg-muted/50 text-[0.7rem] font-semibold uppercase tracking-wide text-muted-foreground shrink-0 border-e">
					Sensors
				</div>
				<div className="relative flex-1 overflow-hidden group">
					<div className="flex w-max gap-8 whitespace-nowrap py-2 ps-4 ticker-track" style={{ animationDuration: `${seconds}s` }}>
						{items.map((tk, i) => (
							<span key={`${tk.key}-${i}`} className="inline-flex items-center gap-1.5 text-sm tabular-nums">
								<span className={tk.dir === 1 ? "text-red-500" : tk.dir === -1 ? "text-green-500" : "text-muted-foreground/60"}>
									{tk.dir === 1 ? "▲" : tk.dir === -1 ? "▼" : "○"}
								</span>
								<span className="text-foreground">{tk.text}</span>
							</span>
						))}
					</div>
				</div>
			</div>
		</div>
	)
}
