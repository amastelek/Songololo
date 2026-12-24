import { useEffect, useRef, useState } from "react"
import { pb } from "@/lib/api"
import type { SnmpNodeRecord } from "@/types"

interface Tick {
	id: string
	node: string
	label: string
	text: string
	dir: 1 | -1
	at: number
}

// categories the ticker watches: power, cooling and environmental/health sensors
const WATCH = new Set(["power", "cooling", "health"])
const MAX_TICKS = 40
const TICK_TTL = 30 * 60_000 // drop a change from the ticker after 30 minutes

/** numeric readings of a node, keyed by category+label, for diffing between polls */
function readings(n: SnmpNodeRecord): Map<string, { v: number; u: string; label: string }> {
	const m = new Map<string, { v: number; u: string; label: string }>()
	for (const mt of n.metrics ?? []) {
		if (WATCH.has(mt.c) && typeof mt.v === "number") {
			m.set(`${mt.c}:${mt.l}`, { v: mt.v, u: mt.u ?? "", label: mt.l })
		}
	}
	for (const mr of n.meters ?? []) {
		if (typeof mr.w === "number") m.set(`power:${mr.n}`, { v: mr.w, u: "W", label: mr.n })
	}
	return m
}

/**
 * Scrolling ticker of power/cooling/environmental sensor readings that changed between polls,
 * with an up/down arrow (fork addition). Changes are detected from realtime node updates.
 */
export function SensorTicker() {
	const [ticks, setTicks] = useState<Tick[]>([])
	const last = useRef<Map<string, Map<string, { v: number; u: string; label: string }>>>(new Map())

	useEffect(() => {
		let unsub: (() => void) | undefined

		const ingest = (n: SnmpNodeRecord, emit: boolean) => {
			const cur = readings(n)
			const prev = last.current.get(n.id)
			if (emit && prev) {
				const fresh: Tick[] = []
				for (const [key, r] of cur) {
					const p = prev.get(key)
					if (p && p.v !== r.v) {
						fresh.push({
							id: `${n.id}:${key}:${n.polled}`,
							node: n.name,
							label: r.label,
							text: `${n.name} · ${r.label} ${r.v}${r.u ? ` ${r.u}` : ""}`,
							dir: r.v > p.v ? 1 : -1,
							at: Date.now(),
						})
					}
				}
				if (fresh.length) {
					setTicks((t) => {
						const cutoff = Date.now() - TICK_TTL
						return [...fresh, ...t].filter((x) => x.at >= cutoff).slice(0, MAX_TICKS)
					})
				}
			}
			last.current.set(n.id, cur)
		}

		// seed baseline (no emit), then listen for changes
		pb.collection<SnmpNodeRecord>("snmp_nodes")
			.getFullList({ fields: "id,name,polled,metrics,meters", requestKey: "ticker-seed" })
			.then((nodes) => {
				for (const n of nodes) ingest(n, false)
			})
			.catch(() => {})
		pb.collection<SnmpNodeRecord>("snmp_nodes")
			.subscribe("*", (e) => ingest(e.record, true))
			.then((u) => {
				unsub = u
			})
		return () => unsub?.()
	}, [])

	if (ticks.length === 0) return null

	// duplicate the list so the marquee loops seamlessly; speed scales with item count
	const items = [...ticks, ...ticks]
	const seconds = Math.max(20, ticks.length * 4)

	return (
		<div className="mb-4 rounded-lg border bg-card overflow-hidden">
			<div className="flex items-stretch">
				<div className="flex items-center gap-1.5 px-3 py-2 bg-muted/50 text-[0.7rem] font-semibold uppercase tracking-wide text-muted-foreground shrink-0 border-e">
					Sensor changes
				</div>
				<div className="relative flex-1 overflow-hidden group">
					<div className="flex gap-8 whitespace-nowrap py-2 ps-4 ticker-track" style={{ animationDuration: `${seconds}s` }}>
						{items.map((tk, i) => (
							<span key={`${tk.id}-${i}`} className="inline-flex items-center gap-1.5 text-sm tabular-nums">
								<span className={tk.dir === 1 ? "text-red-500" : "text-green-500"}>{tk.dir === 1 ? "▲" : "▼"}</span>
								<span className="text-foreground">{tk.text}</span>
							</span>
						))}
					</div>
				</div>
			</div>
		</div>
	)
}
