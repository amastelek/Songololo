import { useEffect, useRef, useState } from "react"
import { pb } from "@/lib/api"
import { $sensorTickerSpeed } from "@/lib/ticker-speed"
import { foldSnmpDuplicates } from "@/lib/snmp-dedup"
import { type SensorKind, isSensorReading, sensorKind } from "@/lib/sensor-kind"
import { formatValue, snmpDeviceType } from "@/lib/snmp"
import type { SnmpNodeRecord } from "@/types"

interface Tick {
	key: string
	name: string
	text: string
	kind: SensorKind
	v: number
	dir: 0 | 1 | -1 // 0 = unchanged (circle), 1 = up, -1 = down
	at: number
}

const ARROW_TTL = 10 * 60_000 // revert an arrow back to a circle after 10 minutes

/** device name colour: environmental green, cooling blue, power orange */
const KIND_CLASS: Record<SensorKind, string> = {
	env: "text-green-600 dark:text-green-400",
	cooling: "text-blue-600 dark:text-blue-400",
	power: "text-orange-600 dark:text-orange-400",
}

interface Reading {
	key: string
	label: string
	v: number
	u: string
	kind: SensorKind
}

/** numeric sensor readings of a node, keyed by category+label */
function readings(n: SnmpNodeRecord): Reading[] {
	const out: Reading[] = []
	const type = snmpDeviceType(n)
	for (const mt of n.metrics ?? []) {
		if (typeof mt.v !== "number" || !isSensorReading(mt)) continue
		out.push({ key: `${n.id}:${mt.c}:${mt.k}`, label: mt.l, v: mt.v, u: mt.u ?? "", kind: sensorKind(mt.c, mt.u, type) })
	}
	for (const mr of n.meters ?? []) {
		if (typeof mr.w === "number") out.push({ key: `${n.id}:meter:${mr.n}`, label: mr.n, v: mr.w, u: "W", kind: "power" })
	}
	// also surface headline temp/power for cooling/power/env nodes that don't emit a metrics array
	if (["cooling", "sensor", "pdu", "power", "ups", "meter"].includes(type)) {
		if (typeof n.summary?.temp === "number" && !out.some((r) => /temp/i.test(r.label)))
			out.push({ key: `${n.id}:sum:temp`, label: "Temp", v: n.summary.temp, u: "°C", kind: sensorKind("cooling", "C", type) })
		if (typeof n.summary?.power === "number" && !out.some((r) => r.u === "W"))
			out.push({ key: `${n.id}:sum:power`, label: "Power", v: n.summary.power, u: "W", kind: "power" })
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
		// the hub replaces node snapshots in bulk, which sends no realtime events, so reload
		const load = async () => {
			let nodes: SnmpNodeRecord[]
			try {
				nodes = await pb.collection<SnmpNodeRecord>("snmp_nodes").getFullList({
					fields:
						"id,system,name,host,status,metrics,meters,summary,devType,profiles,vendor,model,sysDescr,serial,base_mac",
					requestKey: "ticker",
				})
			} catch {
				return
			}
			const now = Date.now()
			const next = new Map<string, Tick>()
			for (const n of foldSnmpDuplicates(nodes)) {
				for (const r of readings(n)) {
					const prev = map.current.get(r.key)
					let dir: Tick["dir"] = prev && now - prev.at <= ARROW_TTL ? prev.dir : 0
					let at = prev?.at ?? now
					if (prev && prev.v !== r.v) {
						dir = r.v > prev.v ? 1 : -1
						at = now
					}
					const text = `${r.label} ${formatValue(r.v, r.u === "C" ? "°C" : r.u)}`
					next.set(r.key, { key: r.key, name: n.name, text, kind: r.kind, v: r.v, dir, at })
				}
			}
			map.current = next
			// changed readings first, then alphabetical
			setTicks(
				[...next.values()].sort(
					(a, b) => Math.abs(b.dir) - Math.abs(a.dir) || a.name.localeCompare(b.name) || a.text.localeCompare(b.text)
				)
			)
		}
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [])

	const seconds = Math.max(25, ticks.length * 4)
	const track = useRef<HTMLDivElement>(null)
	// biome-ignore lint/correctness/useExhaustiveDependencies: the width follows the ticks
	useEffect(() => {
		// one loop moves the track by half its width; the Nodes ticker follows this speed
		$sensorTickerSpeed.set(track.current ? track.current.offsetWidth / 2 / seconds : 0)
	}, [ticks, seconds])

	if (ticks.length === 0) return null

	const items = [...ticks, ...ticks] // duplicate for a seamless loop

	return (
		<div className="mb-4 rounded-lg border bg-card overflow-hidden">
			<div className="flex items-stretch">
				<div className="flex items-center gap-1.5 px-3 py-2 bg-muted/50 text-[0.7rem] font-semibold uppercase tracking-wide text-muted-foreground shrink-0 border-e">
					Sensors
				</div>
				<div className="relative flex-1 overflow-hidden group">
					<div ref={track} className="flex w-max gap-8 whitespace-nowrap py-2 ps-4 ticker-track" style={{ animationDuration: `${seconds}s` }}>
						{items.map((tk, i) => (
							<span key={`${tk.key}-${i}`} className="inline-flex items-center gap-1.5 text-sm tabular-nums">
								<span className={tk.dir === 1 ? "text-red-500" : tk.dir === -1 ? "text-green-500" : "text-muted-foreground/60"}>
									{tk.dir === 1 ? "▲" : tk.dir === -1 ? "▼" : "○"}
								</span>
								<span>
									<span className={`font-medium ${KIND_CLASS[tk.kind]}`}>{tk.name}</span>
									<span className="text-foreground"> · {tk.text}</span>
								</span>
							</span>
						))}
					</div>
				</div>
			</div>
		</div>
	)
}
