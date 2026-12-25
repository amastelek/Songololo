import { useEffect, useMemo, useRef, useState } from "react"
import { AlarmTick, useSensorAlarms } from "@/components/home/sensor-alarms"
import { pb } from "@/lib/api"
import { mixAlarms } from "@/lib/sensor-alarms"
import { $sensorTickerSpeed } from "@/lib/ticker-speed"
import { foldSnmpDuplicates } from "@/lib/snmp-dedup"
import { type SensorKind, type Tone, changeTone, isSensorReading, sensorKind, tickerValue } from "@/lib/sensor-kind"
import { formatValue, isSensorAlert, snmpDeviceType } from "@/lib/snmp"
import type { SnmpNodeRecord } from "@/types"

interface Tick {
	key: string
	name: string
	text: string
	kind: SensorKind
	alert: "" | "critical" | "warning"
	v?: number
	dir: 0 | 1 | -1 // 0 = unchanged (circle), 1 = up, -1 = down
	tone: Tone
	at: number
}

const ARROW_TTL = 10 * 60_000 // revert an arrow back to a circle after 10 minutes

/** device name colour: environmental green, cooling blue, power orange */
const KIND_CLASS: Record<SensorKind, string> = {
	env: "text-green-600 dark:text-green-400",
	cooling: "text-blue-600 dark:text-blue-400",
	power: "text-orange-600 dark:text-orange-400",
}

const TONE_CLASS: Record<Tone, string> = {
	bad: "text-red-500",
	good: "text-green-500",
	neutral: "text-muted-foreground",
}

const ALERT_CLASS = { "": "text-foreground", critical: "text-red-600 dark:text-red-400", warning: "text-amber-600 dark:text-amber-400" }

interface Reading {
	key: string
	metric: string
	name: string
	label: string
	v?: number
	state?: string
	u: string
	kind: SensorKind
	alert?: Tick["alert"]
}

/** a Modbus or BACnet device with its last readings */
interface FieldRecord {
	id: string
	protocol: string
	ip: string
	name: string
	model: string
	status: string
	readings: { name: string; value: number; unit?: string }[] | null
}

function fieldReadings(d: FieldRecord): Reading[] {
	if (d.status === "offline") return []
	return (d.readings ?? [])
		.filter((x) => typeof x.value === "number" && tickerValue({ k: "", l: x.name, v: x.value }))
		.map((x) => ({
			key: `field:${d.id}:${x.name}`,
			metric: "",
			name: d.name || d.model || d.ip,
			label: x.name,
			v: x.value,
			u: x.unit ?? "",
			kind: d.protocol === "modbus" ? "power" : sensorKind("cooling", x.unit, "cooling"),
		}))
}

/** sensor readings and states of a node, keyed by category+label */
function readings(n: SnmpNodeRecord): Reading[] {
	const out: Reading[] = []
	const add = (x: Omit<Reading, "name" | "metric"> & { metric?: string }) => out.push({ metric: "", ...x, name: n.name })
	const type = snmpDeviceType(n)
	for (const mt of n.metrics ?? []) {
		const value = isSensorReading(mt) && tickerValue(mt)
		if (!value) continue
		const alert = !isSensorAlert(mt.s) ? "" : /critical|alarm/i.test(mt.s ?? "") ? "critical" : "warning"
		add({ key: `${n.id}:${mt.c}:${mt.k}`, metric: mt.k, label: mt.l, ...value, u: mt.u ?? "", kind: sensorKind(mt.c, mt.u, type), alert })
	}
	for (const mr of n.meters ?? []) {
		if (typeof mr.w === "number") add({ key: `${n.id}:meter:${mr.n}`, label: mr.n, v: mr.w, u: "W", kind: "power" })
	}
	// also surface headline temp/power for cooling/power/env nodes that don't emit a metrics array
	if (["cooling", "sensor", "pdu", "power", "ups", "meter"].includes(type)) {
		if (typeof n.summary?.temp === "number" && !out.some((r) => /temp/i.test(r.label)))
			add({ key: `${n.id}:sum:temp`, label: "Temp", v: n.summary.temp, u: "°C", kind: sensorKind("cooling", "C", type) })
		if (typeof n.summary?.power === "number" && !out.some((r) => r.u === "W"))
			add({ key: `${n.id}:sum:power`, label: "Power", v: n.summary.power, u: "W", kind: "power" })
	}
	return out
}

/**
 * Scrolling ticker of power/cooling/environmental sensor readings (fork addition). Every
 * reading shows with a circle; when a reading changes between polls it flips to an up/down
 * arrow for a few minutes, then settles back to a circle. Alarms come first and
 * again between the readings.
 */
export function SensorTicker() {
	const [ticks, setTicks] = useState<Tick[]>([])
	const map = useRef<Map<string, Tick>>(new Map())
	const alarms = useSensorAlarms()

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
			const field = await pb
				.collection<FieldRecord>("field_devices")
				.getFullList({ fields: "id,protocol,ip,name,model,status,readings", requestKey: "ticker-field" })
				.catch(() => [])
			const now = Date.now()
			const next = new Map<string, Tick>()
			for (const r of [...foldSnmpDuplicates(nodes).flatMap(readings), ...field.flatMap(fieldReadings)]) {
				const unit = r.u === "C" ? "°C" : r.u
				const prev = map.current.get(r.key)
				const recent = prev && now - prev.at <= ARROW_TTL
				let { dir, tone, at }: Pick<Tick, "dir" | "tone" | "at"> = recent ? prev : { dir: 0, tone: "neutral", at: prev?.at ?? now }
				if (r.v !== undefined && prev?.v !== undefined && prev.v !== r.v) {
					const change = changeTone(r.metric, unit, prev.v, r.v)
					if (change) [dir, tone, at] = [r.v > prev.v ? 1 : -1, change, now]
				}
				const text = `${r.label} ${r.state ?? formatValue(r.v, unit)}`
				next.set(r.key, { key: r.key, name: r.name, text, kind: r.kind, alert: r.alert ?? "", v: r.v, dir, tone, at })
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

	const round = useMemo(() => mixAlarms(alarms, ticks), [alarms, ticks])
	const seconds = Math.max(25, round.length * 4)
	const track = useRef<HTMLDivElement>(null)
	// biome-ignore lint/correctness/useExhaustiveDependencies: the width follows the ticks
	useEffect(() => {
		// one loop moves the track by half its width; the Nodes ticker follows this speed
		$sensorTickerSpeed.set(track.current ? track.current.offsetWidth / 2 / seconds : 0)
	}, [round, seconds])

	if (round.length === 0) return null

	const items = [...round, ...round] // duplicate for a seamless loop

	return (
		<div className="mb-4 rounded-lg border bg-card overflow-hidden">
			<div className="flex items-stretch">
				<div className="flex items-center gap-1.5 px-3 py-2 bg-muted/50 text-[0.7rem] font-semibold uppercase tracking-wide text-muted-foreground justify-center min-w-[6.5rem] whitespace-nowrap shrink-0 border-e">
					Sensors
				</div>
				<div className="relative flex-1 overflow-hidden group">
					<div ref={track} className="flex w-max gap-8 whitespace-nowrap py-2 ps-4 ticker-track" style={{ animationDuration: `${seconds}s` }}>
						{items.map((item, i) => {
							if ("alarm" in item) return <AlarmTick key={`${item.alarm.key}-${i}`} group={item.alarm} />
							const tk = item.reading
							return (
								<span key={`${tk.key}-${i}`} className="inline-flex items-center gap-1.5 text-sm tabular-nums">
									<span className={tk.dir ? TONE_CLASS[tk.tone] : "text-muted-foreground/60"}>
										{tk.dir === 1 ? "▲" : tk.dir === -1 ? "▼" : "○"}
									</span>
									<span>
										<span className={`font-medium ${KIND_CLASS[tk.kind]}`}>{tk.name}</span>
										<span className={ALERT_CLASS[tk.alert]}> · {tk.text}</span>
									</span>
								</span>
							)
						})}
					</div>
				</div>
			</div>
		</div>
	)
}
