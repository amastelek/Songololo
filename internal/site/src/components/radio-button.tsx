import { useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { LoaderCircleIcon, Volume2Icon, VolumeXIcon } from "lucide-react"
import { useEffect } from "react"
import { Button } from "@/components/ui/button"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { $radio, $radioState, beginRadio, endRadio, stationOf, toggleRadio } from "@/lib/radio"
import { cn } from "@/lib/utils"

/** Pauses the radio and plays it again; only there when the radio is on in the settings (fork addition). */
export function RadioButton() {
	const { t } = useLingui()
	const settings = useStore($radio)
	const state = useStore($radioState)
	useEffect(() => {
		beginRadio()
		return endRadio // after signing out
	}, [])
	if (!settings.on) return null
	const name = stationOf(settings).name || t`Radio`
	const text = {
		off: name,
		paused: t`${name}: paused, click to play`,
		waiting: t`${name}: starts with your first click on the page`,
		connecting: t`${name}: connecting...`,
		playing: t`${name}: playing, click to pause`,
		failed: t`${name}: can't be reached, trying again`,
	}[state]
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<Button data-radio variant="ghost" size="icon" onClick={toggleRadio} aria-label={text} aria-pressed={state === "playing"}>
					{state === "connecting" ? (
						<LoaderCircleIcon className="h-[1.2rem] w-[1.2rem] animate-spin" strokeWidth={1.5} />
					) : state === "playing" ? (
						<Volume2Icon className="h-[1.2rem] w-[1.2rem] text-green-600 dark:text-green-500" strokeWidth={1.5} />
					) : (
						<VolumeXIcon className={cn("h-[1.2rem] w-[1.2rem]", state === "failed" && "text-red-600 dark:text-red-400")} strokeWidth={1.5} />
					)}
				</Button>
			</TooltipTrigger>
			<TooltipContent>{text}</TooltipContent>
		</Tooltip>
	)
}
