import { t } from "@lingui/core/macro"
import { CircleCheckIcon, TriangleAlertIcon } from "lucide-react"
import { useEffect, useMemo, useState } from "react"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { pb } from "@/lib/api"
import { type AlarmGroup, type SensorAlarm, groupAlarms } from "@/lib/sensor-alarms"
import { cn, secondsToString } from "@/lib/utils"

/** how long an alarm that is over stays, in green */
const OVER_FOR = 3600_000
const NEXT_AFTER = 5000

const LEVEL = {
	critical: "text-red-600 dark:text-red-400",
	warning: "text-amber-600 dark:text-amber-400",
	over: "text-green-600 dark:text-green-500",
}
const BACK = { critical: "bg-red-500/10", warning: "bg-amber-500/10", over: "bg-green-500/10" }

function many(kind: string, n: number) {
	switch (kind) {
		case "temperature":
			return t`${n} temperature sensors`
		case "humidity":
			return t`${n} humidity sensors`
		case "fire":
			return t`${n} fire and smoke alarms`
		case "water":
			return t`${n} water alarms`
		case "fan":
			return t`${n} fans`
		case "power":
			return t`${n} power supplies`
		case "battery":
			return t`${n} UPS alarms`
		case "load":
			return t`${n} loads`
		case "missing":
			return t`${n} sensors`
	}
	return t`${n} alarms`
}

function groupText(g: AlarmGroup) {
	const one = g.alarms.length === 1 ? g.alarms[0] : null
	const what = one ? [one.label, g.level === "over" ? "" : one.value].filter(Boolean).join(" ") : many(g.kind, g.alarms.length)
	return [what, g.level === "over" ? t`back to normal` : g.status].filter(Boolean).join(": ")
}

function since(ms: number) {
	const s = Math.max(60, (Date.now() - ms) / 1000)
	return secondsToString(s, s >= 2 * 86400 ? "day" : s >= 2 * 3600 ? "hour" : "minute")
}

/** current alarms and the ones that ended in the last hour, grouped, most pressing first */
export function useSensorAlarms(): AlarmGroup[] {
	const [alarms, setAlarms] = useState<SensorAlarm[]>([])
	useEffect(() => {
		let gone = false
		let soon: ReturnType<typeof setTimeout> | undefined
		let unsubscribe: (() => void) | undefined
		const load = () =>
			pb
				.collection<SensorAlarm>("sensor_alarms")
				.getFullList({ filter: `cleared = 0 || cleared > ${Date.now() - OVER_FOR}`, requestKey: "sensor-alarms" })
				.then((list) => !gone && setAlarms(list))
				.catch(() => {})
		load()
		const every = setInterval(load, 60_000)
		// a poll can bring many at once
		pb.collection("sensor_alarms")
			.subscribe("*", () => {
				clearTimeout(soon)
				soon = setTimeout(load, 500)
			})
			.then((off) => {
				if (gone) off()
				else unsubscribe = off
			})
			.catch(() => {})
		return () => {
			gone = true
			clearInterval(every)
			clearTimeout(soon)
			unsubscribe?.()
		}
	}, [])
	return useMemo(() => groupAlarms(alarms), [alarms])
}

/** the alarms, standing still beside the moving readings; several take turns */
export function PinnedAlarms({ groups }: { groups: AlarmGroup[] }) {
	const [at, setAt] = useState(0)
	const [hover, setHover] = useState(false)
	useEffect(() => {
		if (hover || groups.length < 2) return
		const i = setInterval(() => setAt((n) => n + 1), NEXT_AFTER)
		return () => clearInterval(i)
	}, [hover, groups.length])
	if (groups.length === 0) return null
	const index = at % groups.length
	return (
		<Tooltip onOpenChange={setHover}>
			<TooltipTrigger asChild>
				{/* all in one cell, so the width stays the same as they take turns */}
				<div className="grid min-w-0 max-w-[60%] md:max-w-[45%] shrink-0 border-e text-sm font-medium cursor-default" role="status">
					{groups.map((g, i) => {
						const Icon = g.level === "over" ? CircleCheckIcon : TriangleAlertIcon
						return (
							<div
								key={g.key}
								aria-hidden={i !== index}
								className={cn("[grid-area:1/1] flex items-center gap-1.5 min-w-0 px-3 py-2", LEVEL[g.level], BACK[g.level], i !== index && "invisible")}
							>
								<Icon className="size-4 shrink-0" />
								<span className="truncate">
									{g.name} · {groupText(g)}
								</span>
								{groups.length > 1 && (
									<span className="shrink-0 ms-auto text-xs font-normal tabular-nums opacity-80">
										{i + 1}/{groups.length}
									</span>
								)}
							</div>
						)
					})}
				</div>
			</TooltipTrigger>
			<TooltipContent className="max-w-[min(34rem,92vw)] max-h-[70vh] overflow-y-auto">
				<div className="grid gap-2 text-xs leading-relaxed">
					{groups.map((x) => (
						<div key={x.key}>
							<div className={cn("font-semibold", LEVEL[x.level])}>
								{x.name} · {groupText(x)}
							</div>
							{x.alarms.length === 1 ? (
								<div className="text-muted-foreground">
									{x.level === "over" ? t`ended ${since(x.alarms[0].cleared)} ago` : t`for ${since(x.alarms[0].started)}`}
								</div>
							) : (
								<div className="text-muted-foreground">
									{x.alarms
										.slice(0, 40)
										.map((a) => [a.label, x.level === "over" ? "" : a.value].filter(Boolean).join(" "))
										.join(", ")}
									{x.alarms.length > 40 && " …"}
								</div>
							)}
						</div>
					))}
				</div>
			</TooltipContent>
		</Tooltip>
	)
}
