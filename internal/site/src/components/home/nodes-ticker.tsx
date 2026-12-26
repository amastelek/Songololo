import { useStore } from "@nanostores/react"
import {
	ActivityIcon,
	ArrowDownIcon,
	ArrowRightLeftIcon,
	ArrowUpIcon,
	CableIcon,
	ClipboardListIcon,
	CopyXIcon,
	EyeOffIcon,
	GaugeIcon,
	GlobeIcon,
	MinusIcon,
	PlusIcon,
	RadarIcon,
	RefreshCwIcon,
	RotateCcwIcon,
	ServerCogIcon,
	TriangleAlertIcon,
	Undo2Icon,
	UnplugIcon,
	WrenchIcon,
} from "lucide-react"
import { useEffect, useLayoutEffect, useRef, useState } from "react"
import { pb } from "@/lib/api"
import { repeatFresh } from "@/lib/node-events"
import { $features } from "@/lib/features"
import { $sensorTickerSpeed } from "@/lib/ticker-speed"

/**
 * Nodes ticker (fork addition): what happened to nodes in the last day. The hub records the
 * events as polls and scans come in (internal/hub/nodeevents). Sensor readings are the
 * sensor ticker's.
 */

const DAY = 24 * 3600_000
/** relative to the sensor ticker above it */
const SPEED = 0.8
/** pixels per second when there is no sensor ticker to follow */
const DEFAULT_SPEED = 90

interface NodeEvent {
	id: string
	kind: string
	name: string
	text: string
	at: number
}

const KINDS: Record<string, { icon: typeof PlusIcon; className: string }> = {
	reboot: { icon: RotateCcwIcon, className: "text-amber-600 dark:text-amber-400" },
	down: { icon: ArrowDownIcon, className: "text-red-600 dark:text-red-400" },
	up: { icon: ArrowUpIcon, className: "text-green-600 dark:text-green-400" },
	added: { icon: PlusIcon, className: "text-blue-600 dark:text-blue-400" },
	removed: { icon: MinusIcon, className: "text-red-600 dark:text-red-400" },
	new: { icon: PlusIcon, className: "text-blue-600 dark:text-blue-400" },
	gone: { icon: EyeOffIcon, className: "text-muted-foreground" },
	back: { icon: Undo2Icon, className: "text-green-600 dark:text-green-400" },
	spike: { icon: ActivityIcon, className: "text-fuchsia-600 dark:text-fuchsia-400" },
	scan: { icon: RadarIcon, className: "text-cyan-600 dark:text-cyan-400" },
	poll: { icon: RefreshCwIcon, className: "text-teal-600 dark:text-teal-400" },
	portdown: { icon: UnplugIcon, className: "text-red-600 dark:text-red-400" },
	portup: { icon: CableIcon, className: "text-green-600 dark:text-green-400" },
	errors: { icon: TriangleAlertIcon, className: "text-amber-600 dark:text-amber-400" },
	change: { icon: WrenchIcon, className: "text-amber-600 dark:text-amber-400" },
	moved: { icon: ArrowRightLeftIcon, className: "text-violet-600 dark:text-violet-400" },
	conflict: { icon: CopyXIcon, className: "text-red-600 dark:text-red-400" },
	probedown: { icon: GlobeIcon, className: "text-red-600 dark:text-red-400" },
	probeup: { icon: GlobeIcon, className: "text-green-600 dark:text-green-400" },
	summary: { icon: ClipboardListIcon, className: "text-sky-600 dark:text-sky-400" },
	standin: { icon: ServerCogIcon, className: "text-amber-600 dark:text-amber-400" },
	speedtest: { icon: GaugeIcon, className: "text-indigo-600 dark:text-indigo-400" },
}

// Fetched apart, so frequent events don't push out the ones that matter
const GROUPS = [
	{ kinds: ["reboot", "down", "up", "added", "removed", "conflict", "change", "probedown", "probeup", "standin"], hours: 24, max: 30 },
	{ kinds: ["portdown", "portup"], hours: 24, max: 15 },
	{ kinds: ["scan"], hours: 24, max: 8 },
	{ kinds: ["errors"], hours: 24, max: 8 },
	{ kinds: ["summary"], hours: 24, max: 5 },
	{ kinds: ["new", "gone", "back", "moved"], hours: 24, max: 15 },
	{ kinds: ["spike"], hours: 2, max: 10 },
	{ kinds: ["speedtest"], hours: 24, max: 5 },
	// one per agent, the hub updates it
	{ kinds: ["poll"], hours: 1, max: 10 },
]

function ago(at: number, now: number) {
	const min = Math.max(0, Math.round((now - at) / 60_000))
	if (min < 1) return "just now"
	if (min < 60) return `${min} min ago`
	return `${Math.floor(min / 60)} h ago`
}

async function fetchEvents(): Promise<NodeEvent[]> {
	const now = Date.now()
	const pages = await Promise.all(
		GROUPS.map((g) =>
			pb.collection<NodeEvent>("node_events").getList(1, g.max, {
				filter: `at > ${now - Math.min(DAY, g.hours * 3600_000)} && (${g.kinds.map((k) => `kind="${k}"`).join(" || ")})`,
				sort: "-at",
				fields: "id,kind,name,text,at",
				skipTotal: true,
				requestKey: null,
			})
		)
	)
	return pages.flatMap((p) => p.items).sort((a, b) => b.at - a.at)
}

export function NodesTicker() {
	const features = useStore($features)
	const sensorSpeed = useStore($sensorTickerSpeed)
	const [events, setEvents] = useState<NodeEvent[] | null>(null)
	const [now, setNow] = useState(() => Date.now())
	const box = useRef<HTMLDivElement>(null)
	const copy = useRef<HTMLDivElement>(null)
	// how often the events repeat to fill the width, and how wide one filled copy is
	const [size, setSize] = useState({ repeat: 1, width: 0 })

	useEffect(() => {
		let stopped = false
		let pending: ReturnType<typeof setTimeout> | undefined
		const load = () =>
			fetchEvents()
				.then((list) => {
					if (stopped) return
					setEvents(list)
					setNow(Date.now())
				})
				.catch(() => {})
		load()
		const timer = setInterval(load, 60_000)
		// new events show right away; several at once reload once
		const sub = pb
			.collection("node_events")
			.subscribe("*", () => {
				clearTimeout(pending)
				pending = setTimeout(load, 1000)
			})
			.catch(() => undefined)
		return () => {
			stopped = true
			clearInterval(timer)
			clearTimeout(pending)
			sub.then((unsub) => unsub?.())
		}
	}, [])

	// biome-ignore lint/correctness/useExhaustiveDependencies: measured again when the text changes
	useLayoutEffect(() => {
		const measure = () => {
			if (!box.current || !copy.current) return
			setSize((cur) => {
				const width = copy.current?.offsetWidth ?? 0
				const one = width / cur.repeat
				const repeat = one > 0 ? Math.max(1, Math.ceil((box.current?.offsetWidth ?? 0) / one)) : 1
				return repeat === cur.repeat && width === cur.width ? cur : { repeat, width: one * repeat }
			})
		}
		measure()
		const ro = new ResizeObserver(measure)
		if (box.current) ro.observe(box.current)
		return () => ro.disconnect()
	}, [events, now])

	const on = features?.features
	if (!events || (on && !on.snmp && !on.nodes)) return null

	const round = repeatFresh(events, now)
	const speed = (sensorSpeed || DEFAULT_SPEED) * SPEED
	const items = (n: number) =>
		Array.from({ length: size.repeat }, (_, r) =>
			events.length === 0 ? (
				<span key={`${n}-${r}`} className="pe-24 text-sm text-muted-foreground">
					No node events in the last 24 hours
				</span>
			) : (
				round.map((ev, i) => {
					const kind = KINDS[ev.kind] ?? KINDS.scan
					return (
						<span key={`${n}-${r}-${i}-${ev.id}`} className="inline-flex items-center gap-1.5 pe-8 text-sm tabular-nums">
							<kind.icon className={`size-3.5 shrink-0 ${kind.className}`} />
							<span className={`font-medium ${kind.className}`}>{ev.name}</span>
							<span className="text-foreground">{ev.text}</span>
							<span className="text-muted-foreground text-xs">{ago(ev.at, now)}</span>
						</span>
					)
				})
			)
		)

	return (
		<div className="mb-4 rounded-lg border bg-card overflow-hidden">
			<div className="flex items-stretch">
				<div className="flex items-center justify-center min-w-[6.5rem] whitespace-nowrap px-3 py-2 bg-muted/50 text-[0.7rem] font-semibold uppercase tracking-wide text-muted-foreground shrink-0 border-e">
					Nodes
				</div>
				<div ref={box} className="relative flex-1 min-w-0 overflow-hidden group">
					<div
						className="flex w-max whitespace-nowrap py-2 ticker-track nodes-ticker-track"
						style={size.width ? { animationDuration: `${(size.width / speed).toFixed(2)}s` } : undefined}
					>
						{/* two equal copies: moving by one of them loops without a jump */}
						<div ref={copy} className="flex shrink-0">
							{items(0)}
						</div>
						<div className="flex shrink-0" aria-hidden>
							{items(1)}
						</div>
					</div>
				</div>
			</div>
		</div>
	)
}
