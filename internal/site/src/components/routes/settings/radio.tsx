import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { ExternalLinkIcon } from "lucide-react"
import { useState } from "react"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import Slider from "@/components/ui/slider"
import { Switch } from "@/components/ui/switch"
import { $radio, $radioState, OWN_STATION, setRadio, STATIONS, streamAddress } from "@/lib/radio"

/** Radio in the background (fork addition). */
export default function RadioSettings() {
	const { t } = useLingui()
	const { on, station, volume, ownName, ownStream } = useStore($radio)
	const state = useStore($radioState)
	const own = station === OWN_STATION
	const status = own && !ownStream ? t`Fill in the address of the stream` : {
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
							<SelectItem value={OWN_STATION}>
								<Trans>Another station...</Trans>
							</SelectItem>
						</SelectContent>
					</Select>
					{own ? (
						<OwnStation name={ownName} stream={ownStream} />
					) : (
					<a
						href={STATIONS[station].page}
						target="_blank"
						rel="noopener noreferrer"
						className="inline-flex w-fit items-center gap-1 text-sm text-muted-foreground underline underline-offset-2"
					>
						{STATIONS[station].page.replace(/^https:\/\/(www\.)?/, "").replace(/\/.*$/, "")}
						<ExternalLinkIcon className="size-3" />
					</a>
					)}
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

/** saved when a field is left or on Enter, as every change starts the stream again */
function OwnStation({ name, stream }: { name: string; stream: string }) {
	const { t } = useLingui()
	const [text, setText] = useState({ name, stream })
	const bad = !!text.stream.trim() && !streamAddress(text.stream)
	// a page on https doesn't get to play from http
	const mixed = location.protocol === "https:" && streamAddress(text.stream)?.protocol === "http:"
	const save = () => {
		if (!bad && (text.name !== name || text.stream !== stream)) setRadio({ ownName: text.name.trim(), ownStream: text.stream.trim() })
	}
	return (
		<form
			className="grid gap-2"
			onSubmit={(e) => {
				e.preventDefault()
				save()
			}}
		>
			<Input value={text.name} onChange={(e) => setText({ ...text, name: e.target.value })} onBlur={save} maxLength={60} placeholder={t`Name`} aria-label={t`Name of the station`} />
			<Input
				value={text.stream}
				onChange={(e) => setText({ ...text, stream: e.target.value })}
				onBlur={save}
				maxLength={500}
				placeholder="https://.../stream.mp3"
				aria-label={t`Address of the stream`}
				aria-invalid={bad}
				spellCheck={false}
			/>
			<button type="submit" className="sr-only">
				<Trans>Save</Trans>
			</button>
			<p className={bad || mixed ? "text-sm text-amber-600 dark:text-amber-400" : "text-sm text-muted-foreground"}>
				{bad ? (
					<Trans>That isn't a web address.</Trans>
				) : mixed ? (
					<Trans>This page is on https, so the browser won't play a stream from http.</Trans>
				) : (
					<Trans>
						The address of the sound itself (mp3 or aac), not of the station's page. To find it, open the page, press F12, choose Network and Media, and
						press play: it is the address that appears.
					</Trans>
				)}
			</p>
		</form>
	)
}
