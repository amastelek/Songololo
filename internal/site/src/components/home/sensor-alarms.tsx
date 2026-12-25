import { t } from "@lingui/core/macro"
import { CircleCheckIcon, TriangleAlertIcon } from "lucide-react"
import { useEffect, useMemo, useState } from "react"
import { pb } from "@/lib/api"
import { type AlarmGroup, type SensorAlarm, groupAlarms, valueRange } from "@/lib/sensor-alarms"
import { cn } from "@/lib/utils"

/** how long an alarm that is over stays, in green */
const OVER_FOR = 3600_000

const LEVEL = {
	critical: "text-red-600 dark:text-red-400",
	warning: "text-amber-600 dark:text-amber-400",
	over: "text-green-600 dark:text-green-500",
}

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
	const what = one ? [one.label, g.level === "over" ? "" : one.value].filter(Boolean).join(" ") : [many(g.kind, g.alarms.length), g.level === "over" ? "" : valueRange(g.alarms)].filter(Boolean).join(" ")
	const told = one?.value.toLowerCase().includes(g.status.toLowerCase()) // "Normal with Warning"
	return [what, g.level === "over" ? t`back to normal` : told ? "" : g.status].filter(Boolean).join(": ")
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

/** an alarm, or several alike, passing by in the ticker */
export function AlarmTick({ group: g }: { group: AlarmGroup }) {
	const Icon = g.level === "over" ? CircleCheckIcon : TriangleAlertIcon
	return (
		<span className={cn("inline-flex items-center gap-1.5 text-sm font-medium tabular-nums", LEVEL[g.level])}>
			<Icon className="size-4 shrink-0" />
			{g.name} · {groupText(g)}
		</span>
	)
}
