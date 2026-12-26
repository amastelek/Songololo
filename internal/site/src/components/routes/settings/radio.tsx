import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { ExternalLinkIcon } from "lucide-react"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import Slider from "@/components/ui/slider"
import { Switch } from "@/components/ui/switch"
import { $radio, $radioState, setRadio, STATIONS } from "@/lib/radio"

/** Radio in the background (fork addition). */
export default function RadioSettings() {
	const { t } = useLingui()
	const { on, station, volume } = useStore($radio)
	const state = useStore($radioState)
	const status = {
		off: "",
		paused: t`Paused`,
		waiting: t`Starts with your next click`,
		connecting: t`Connecting...`,
		playing: t`Playing`,
		failed: t`The station can't be reached from this browser, trying again`,
	}[state]
	return (
		<div>
			<h3 className="text-xl font-medium mb-2">
				<Trans>Radio</Trans>
			</h3>
			<p className="text-sm text-muted-foreground leading-relaxed">
				<Trans>
					Plays in the background while Songololo is open. These settings are for this browser only, and work at once. The button in the menu bar pauses
					it.
				</Trans>
			</p>
			<Separator className="my-4" />
			<div className="grid gap-5 max-w-md">
				<div className="flex items-center gap-3">
					<Switch id="radio-on" checked={on} onCheckedChange={(on) => setRadio({ on })} />
					<Label htmlFor="radio-on">
						<Trans>Play the radio</Trans>
					</Label>
					<span className={state === "failed" ? "text-sm text-red-600 dark:text-red-400" : "text-sm text-muted-foreground"}>{status}</span>
				</div>
				<div className="grid gap-2">
					<Label htmlFor="radio-station">
						<Trans>Station</Trans>
					</Label>
					<Select value={station} onValueChange={(station) => setRadio({ station })}>
						<SelectTrigger id="radio-station">
							<SelectValue />
						</SelectTrigger>
						<SelectContent>
							{Object.entries(STATIONS).map(([key, s]) => (
								<SelectItem key={key} value={key}>
									{s.name}
								</SelectItem>
							))}
						</SelectContent>
					</Select>
					<a
						href={STATIONS[station].page}
						target="_blank"
						rel="noopener noreferrer"
						className="inline-flex w-fit items-center gap-1 text-sm text-muted-foreground underline underline-offset-2"
					>
						{STATIONS[station].page.replace(/^https:\/\/(www\.)?/, "").replace(/\/.*$/, "")}
						<ExternalLinkIcon className="size-3" />
					</a>
				</div>
				<div className="grid gap-3">
					<Label htmlFor="radio-volume">
						<Trans>Volume</Trans> ({volume}%)
					</Label>
					<Slider id="radio-volume" value={[volume]} onValueChange={(v) => setRadio({ volume: v[0] })} min={0} max={100} step={1} />
				</div>
			</div>
		</div>
	)
}
