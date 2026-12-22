import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { LoaderCircleIcon, SaveIcon } from "lucide-react"
import { useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import { Switch } from "@/components/ui/switch"
import { toast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"

/** Weekly security scan of every node in the Nodes app (fork addition). */

interface Schedule {
	enabled: boolean
	weekday: number
	time: string
	lastRun?: number
	nextRun?: number
	zone?: string
	canEdit?: boolean
}

function weekdays() {
	return [t`Sunday`, t`Monday`, t`Tuesday`, t`Wednesday`, t`Thursday`, t`Friday`, t`Saturday`]
}

/** whether agent hosts' neighbour tables feed the Nodes app */
function HostNeighbours() {
	const [st, setSt] = useState<{ enabled: boolean; canEdit: boolean } | null>(null)
	const [saving, setSaving] = useState(false)
	useEffect(() => {
		pb.send<{ enabled: boolean; canEdit: boolean }>("/api/beszel/nodes/host-neighbours", {})
			.then(setSt)
			.catch(() => setSt(null))
	}, [])
	if (!st) return null
	const set = async (on: boolean) => {
		setSaving(true)
		try {
			setSt(await pb.send("/api/beszel/nodes/host-neighbours", { method: "PUT", body: { enabled: on } }))
			toast({ title: t`Settings saved` })
		} catch (e) {
			toast({ title: t`Failed to save settings`, description: (e as Error).message, variant: "destructive" })
		} finally {
			setSaving(false)
		}
	}
	return (
		<div className="flex items-center justify-between gap-4 max-w-md">
			<Label htmlFor="host-neigh" className="grid gap-1 font-normal">
				<span className="font-medium">
					<Trans>Agent hosts' neighbour tables</Trans>
				</span>
				<span className="text-sm text-muted-foreground leading-relaxed">
					<Trans>
						Every 10 minutes each agent sends its host's ARP and neighbour table (ip neigh) and its own
						addresses. They fill in nodes and IP addresses no SNMP switch or router reports, shown on the
						host's interface; a switch port always wins.
					</Trans>
				</span>
			</Label>
			<Switch id="host-neigh" checked={st.enabled} disabled={!st.canEdit || saving} onCheckedChange={set} />
		</div>
	)
}

export default function NodeScanSettings() {
	const [sc, setSc] = useState<Schedule | null>(null)
	const [saving, setSaving] = useState(false)

	useEffect(() => {
		pb.send<Schedule>("/api/beszel/node-scan-schedule", {})
			.then(setSc)
			.catch((e: Error) => toast({ title: t`Error`, description: e.message, variant: "destructive" }))
	}, [])

	async function save(next: Schedule) {
		setSaving(true)
		try {
			const r = await pb.send<Schedule>("/api/beszel/node-scan-schedule", {
				method: "PUT",
				body: { enabled: next.enabled, weekday: next.weekday, time: next.time },
			})
			setSc(r)
			toast({ title: t`Settings saved` })
		} catch (e) {
			toast({ title: t`Failed to save settings`, description: (e as Error).message, variant: "destructive" })
		} finally {
			setSaving(false)
		}
	}

	const days = weekdays()
	const edit = !!sc?.canEdit

	return (
		<div>
			<div>
				<h3 className="text-xl font-medium mb-2">
					<Trans>Nodes</Trans>
				</h3>
				<p className="text-sm text-muted-foreground leading-relaxed">
					<Trans>Where the Nodes app finds devices, and when it scans them.</Trans>
				</p>
			</div>
			<Separator className="my-4" />
			<HostNeighbours />
			<Separator className="my-6" />
			<div>
				<h4 className="text-lg font-medium mb-2">
					<Trans>Weekly scan</Trans>
				</h4>
				<p className="text-sm text-muted-foreground leading-relaxed">
					<Trans>
						Scan every node with an IP address in the Nodes app once a week: open ports, known vulnerabilities and
						response time. Each agent scans the nodes behind the switches it polls, two at a time.
					</Trans>
				</p>
			</div>
			<Separator className="my-4" />
			{!sc ? (
				<LoaderCircleIcon className="animate-spin size-6 opacity-60" />
			) : (
				<div className="grid gap-5 max-w-md">
					<div className="flex items-center justify-between gap-4">
						<Label htmlFor="scan-enabled" className="grid gap-1 font-normal">
							<span className="font-medium">
								<Trans>Weekly scan</Trans>
							</span>
							<span className="text-sm text-muted-foreground">
								{sc.enabled ? <Trans>On</Trans> : <Trans>Off: nodes are only scanned when you ask</Trans>}
							</span>
						</Label>
						<Switch
							id="scan-enabled"
							checked={sc.enabled}
							disabled={!edit || saving}
							onCheckedChange={(on) => save({ ...sc, enabled: on })}
						/>
					</div>
					<div className="grid grid-cols-2 gap-3">
						<div className="grid gap-1.5">
							<Label htmlFor="scan-day">
								<Trans>Day</Trans>
							</Label>
							<Select
								value={String(sc.weekday)}
								disabled={!edit || !sc.enabled}
								onValueChange={(v) => setSc({ ...sc, weekday: Number(v) })}
							>
								<SelectTrigger id="scan-day">
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									{[1, 2, 3, 4, 5, 6, 0].map((d) => (
										<SelectItem key={d} value={String(d)}>
											{days[d]}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						</div>
						<div className="grid gap-1.5">
							<Label htmlFor="scan-time">
								<Trans>Time</Trans>
							</Label>
							<Input
								id="scan-time"
								type="time"
								step={60}
								value={sc.time}
								disabled={!edit || !sc.enabled}
								onChange={(e) => setSc({ ...sc, time: e.target.value })}
							/>
						</div>
					</div>
					<p className="text-sm text-muted-foreground -mt-2">
						<Trans>In the hub's time zone, {sc.zone}.</Trans>
					</p>
					{edit && (
						<Button className="w-fit" disabled={saving || !sc.enabled} onClick={() => save(sc)}>
							{saving ? (
								<LoaderCircleIcon className="size-4 me-1.5 animate-spin" />
							) : (
								<SaveIcon className="size-4 me-1.5" />
							)}
							<Trans>Save</Trans>
						</Button>
					)}
					{!edit && (
						<p className="text-sm text-muted-foreground">
							<Trans>Only admins can change the schedule.</Trans>
						</p>
					)}
					<dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1 text-sm">
						{sc.enabled && sc.nextRun ? (
							<>
								<dt className="text-muted-foreground">
									<Trans>Next scan</Trans>
								</dt>
								<dd>{new Date(sc.nextRun).toLocaleString()}</dd>
							</>
						) : null}
						{sc.lastRun ? (
							<>
								<dt className="text-muted-foreground">
									<Trans>Last scheduled scan</Trans>
								</dt>
								<dd>{new Date(sc.lastRun).toLocaleString()}</dd>
							</>
						) : null}
					</dl>
				</div>
			)}
		</div>
	)
}
