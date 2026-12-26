import { t } from "@lingui/core/macro"
import { useStore } from "@nanostores/react"
import { ArrowDownIcon, CircleCheckIcon, ExternalLinkIcon, MegaphoneIcon, RotateCcwIcon, TriangleAlertIcon } from "lucide-react"
import { useEffect, useLayoutEffect, useRef, useState } from "react"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { pb } from "@/lib/api"
import { $sensorTickerSpeed, infraSpeed } from "@/lib/ticker-speed"
import { cn } from "@/lib/utils"

/**
 * The internet provider's outage notices, running through the RAG INFRA line (fork addition).
 * The hub reads the feed once an hour (internal/hub/outages.go); a notice stays a few hours.
 * SNMP devices that went down, came back or restarted, and alerts that a monitoring service posts
 * to the webhook, come with them.
 */

export interface Outage {
	id: string
	title: string
	text?: string
	link?: string
	at: number
	resolved?: boolean
	/** of an SNMP device, or an alert from the webhook */
	kind?: "restart" | "down" | "degraded" | "up" | "test" | "info"
}

function lookOf(o: Outage) {
	if (o.kind === "down") return { Icon: ArrowDownIcon, color: "text-red-600 dark:text-red-400" }
	if (o.kind === "restart") return { Icon: RotateCcwIcon, color: "text-amber-600 dark:text-amber-400" }
	if (o.kind === "test" || o.kind === "info") return { Icon: MegaphoneIcon, color: "text-sky-600 dark:text-sky-400" }
	return o.resolved
		? { Icon: CircleCheckIcon, color: "text-green-600 dark:text-green-400" }
		: { Icon: TriangleAlertIcon, color: "text-amber-600 dark:text-amber-400" }
}

export function useOutages() {
	const [list, setList] = useState<Outage[]>([])
	useEffect(() => {
		const load = () =>
			pb
				.send<Outage[]>("/api/beszel/outages", { requestKey: "outages" })
				// the same list keeps the ticker where it is
				.then((next) => setList((cur) => (JSON.stringify(cur) === JSON.stringify(next) ? cur : next)))
				.catch(() => {})
		load()
		const i = setInterval(load, 20_000)
		return () => clearInterval(i)
	}, [])
	return list
}

const when = (at: number) => new Date(at).toLocaleString(undefined, { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })

export function OutageTicker({ list }: { list: Outage[] }) {
	const sensorSpeed = useStore($sensorTickerSpeed)
	const box = useRef<HTMLDivElement>(null)
	const copy = useRef<HTMLDivElement>(null)
	const [size, setSize] = useState({ repeat: 1, width: 0 })
	const [open, setOpen] = useState("")

	// biome-ignore lint/correctness/useExhaustiveDependencies: measured again when the text changes
	useLayoutEffect(() => {
		const measure = () =>
			setSize((cur) => {
				const one = (copy.current?.offsetWidth ?? 0) / cur.repeat
				const repeat = one > 0 ? Math.max(1, Math.ceil((box.current?.offsetWidth ?? 0) / one)) : 1
				const width = one * repeat
				return repeat === cur.repeat && width === cur.width ? cur : { repeat, width }
			})
		measure()
		const ro = new ResizeObserver(measure)
		if (box.current) ro.observe(box.current)
		return () => ro.disconnect()
	}, [list])

	const items = (n: number) =>
		Array.from({ length: size.repeat }, (_, r) =>
			list.map((o) => {
				const key = `${n}-${r}-${o.id}`
				const { Icon, color } = lookOf(o)
				return (
					<Tooltip key={key} open={open === key} onOpenChange={(on) => setOpen((cur) => (on ? key : cur === key ? "" : cur))}>
						<TooltipTrigger asChild>
							<button type="button" tabIndex={n || r ? -1 : 0} className="inline-flex items-center gap-1.5 me-10 text-sm cursor-default">
								<Icon className={cn("size-3.5 shrink-0", color)} />
								<span className={cn("font-medium", color)}>{o.title}</span>
								<span className="text-xs text-muted-foreground tabular-nums">{when(o.at)}</span>
							</button>
						</TooltipTrigger>
						<TooltipContent className="max-w-md max-h-[60vh] overflow-y-auto text-wrap" aria-label={o.title}>
							<div className={cn("font-semibold", color)}>{o.title}</div>
							<div className="text-xs text-muted-foreground">{when(o.at)}</div>
							{o.text && o.text !== o.title && <div className="mt-1.5 text-xs leading-relaxed whitespace-pre-line break-words">{o.text}</div>}
							{o.link && (
								<a href={o.link} target="_blank" rel="noopener noreferrer" className="mt-1.5 inline-flex items-center gap-1 text-xs underline underline-offset-2">
									{t`Open the notice`}
									<ExternalLinkIcon className="size-3" />
								</a>
							)}
						</TooltipContent>
					</Tooltip>
				)
			})
		)

	return (
		<div ref={box} role="marquee" aria-label={t`Outage notices`} className="relative flex-1 min-w-72 overflow-hidden group">
			<div
				className="flex w-max whitespace-nowrap ticker-track"
				style={{
					animationDuration: size.width ? `${(size.width / infraSpeed(sensorSpeed)).toFixed(2)}s` : undefined,
					// it also waits while the pointer is on the notice itself
					animationPlayState: open ? "paused" : undefined,
				}}
			>
				<div ref={copy} className="flex shrink-0">
					{items(0)}
				</div>
				<div className="flex shrink-0" aria-hidden>
					{items(1)}
				</div>
			</div>
		</div>
	)
}
