import { Trans } from "@lingui/react/macro"
import { ClockIcon } from "lucide-react"
import { useEffect, useState } from "react"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { pb } from "@/lib/api"

interface HubInfo {
	hubUptime: number
	hostUptime: number
}

/** humanise a duration in seconds as the two largest units, e.g. "5d 3h", "2h 14m", "8m" */
function dur(s: number) {
	if (s <= 0) return "—"
	const d = Math.floor(s / 86400)
	const h = Math.floor((s % 86400) / 3600)
	const m = Math.floor((s % 3600) / 60)
	if (d > 0) return `${d}d ${h}h`
	if (h > 0) return `${h}h ${m}m`
	return `${m}m`
}

/** Host system uptime and hub process running time, shown next to the logo (fork addition). */
export function HubUptime() {
	const [info, setInfo] = useState<HubInfo | null>(null)
	useEffect(() => {
		const load = () => pb.send<HubInfo>("/api/beszel/hubinfo", {}).then(setInfo).catch(() => {})
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [])
	if (!info) return null
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<div className="hidden lg:flex items-center gap-1.5 text-[0.7rem] text-muted-foreground tabular-nums cursor-default select-none">
					<ClockIcon className="size-3.5" />
					{info.hostUptime > 0 && <span>{dur(info.hostUptime)}</span>}
					<span className="opacity-50">·</span>
					<span>
						<Trans>hub {dur(info.hubUptime)}</Trans>
					</span>
				</div>
			</TooltipTrigger>
			<TooltipContent>
				<div className="text-xs leading-relaxed">
					{info.hostUptime > 0 && (
						<div>
							<Trans>Host up {dur(info.hostUptime)}</Trans>
						</div>
					)}
					<div>
						<Trans>Hub running {dur(info.hubUptime)}</Trans>
					</div>
				</div>
			</TooltipContent>
		</Tooltip>
	)
}
