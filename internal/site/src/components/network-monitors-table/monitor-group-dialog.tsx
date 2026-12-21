/** Songololo: create or edit a network monitor group and pick its members */
import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { LoaderCircleIcon } from "lucide-react"
import { useEffect, useMemo, useState } from "react"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { useToast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"
import { getMonitorProtocolLabel, getMonitorTarget } from "@/lib/network-monitor-utils"
import { $allSystemsById } from "@/lib/stores"
import type { NetworkMonitorGroupRecord, NetworkMonitorRecord } from "@/types"

export function MonitorGroupDialog({
	open,
	setOpen,
	group,
	systemId,
	monitors,
}: {
	open: boolean
	setOpen: (open: boolean) => void
	/** edit this group; create one when missing */
	group?: NetworkMonitorGroupRecord | null
	/** fixed system on a system page */
	systemId?: string
	/** real monitors (not group rows) to choose members from */
	monitors: NetworkMonitorRecord[]
}) {
	const { toast } = useToast()
	const systems = useStore($allSystemsById)
	const [system, setSystem] = useState("")
	const [name, setName] = useState("")
	const [members, setMembers] = useState<Set<string>>(new Set())
	const [saving, setSaving] = useState(false)

	// systems that have monitors to group
	const systemOptions = useMemo(() => {
		const ids = new Set(monitors.map((m) => m.system))
		return [...ids].sort((a, b) => (systems[a]?.name ?? a).localeCompare(systems[b]?.name ?? b))
	}, [monitors, systems])

	useEffect(() => {
		if (!open) return
		if (group) {
			setSystem(group.system)
			setName(group.name)
			setMembers(new Set(monitors.filter((m) => m.group === group.id).map((m) => m.id)))
		} else {
			setSystem(systemId || systemOptions[0] || "")
			setName("")
			setMembers(new Set())
		}
	}, [open, group?.id])

	const candidates = monitors
		.filter((m) => m.system === system)
		.sort((a, b) => (a.name || a.target).localeCompare(b.name || b.target))

	async function save() {
		if (!name.trim() || !system) {
			toast({ variant: "destructive", title: t`Error`, description: t`A group needs a name and a system.` })
			return
		}
		setSaving(true)
		try {
			const saved = group
				? await pb.collection("network_monitor_groups").update(group.id, { name: name.trim() })
				: await pb.collection("network_monitor_groups").create({ system, name: name.trim() })
			// only monitors whose membership changes are updated
			const changes = candidates.filter((m) => members.has(m.id) !== (m.group === saved.id))
			let batch = pb.createBatch()
			let inBatch = 0
			for (const m of changes) {
				batch.collection("network_monitors").update(m.id, { group: members.has(m.id) ? saved.id : "" })
				if (++inBatch >= 20) {
					await batch.send({ requestKey: null })
					batch = pb.createBatch()
					inBatch = 0
				}
			}
			if (inBatch) await batch.send({ requestKey: null })
			toast({ title: group ? t`Group updated` : t`Group created` })
			setOpen(false)
		} catch (err: unknown) {
			const e = err as { message?: string; response?: { data?: Record<string, { message?: string }> } }
			const detail = Object.values(e.response?.data ?? {})
				.map((d) => d?.message)
				.filter(Boolean)
				.join(", ")
			toast({ variant: "destructive", title: t`Error`, description: detail || e.message })
		} finally {
			setSaving(false)
		}
	}

	return (
		<Dialog open={open} onOpenChange={setOpen}>
			<DialogContent className="max-w-lg">
				<DialogHeader>
					<DialogTitle>{group ? <Trans>Edit monitor group</Trans> : <Trans>Add monitor group</Trans>}</DialogTitle>
					<DialogDescription>
						<Trans>
							A group is reported like one monitor: the average response time and loss of its monitors. Monitors of
							one system can be grouped.
						</Trans>
					</DialogDescription>
				</DialogHeader>
				<div className="grid gap-3">
					<div className="grid gap-1.5">
						<Label htmlFor="group-name">
							<Trans>Name</Trans>
						</Label>
						<Input
							id="group-name"
							value={name}
							placeholder={t`e.g. Internet Probe`}
							onChange={(e) => setName(e.target.value)}
						/>
					</div>
					{!systemId && (
						<div className="grid gap-1.5">
							<Label>
								<Trans>System</Trans>
							</Label>
							<Select
								value={system}
								onValueChange={(v) => {
									setSystem(v)
									setMembers(new Set())
								}}
								disabled={!!group}
							>
								<SelectTrigger>
									<SelectValue placeholder={t`Select a system`} />
								</SelectTrigger>
								<SelectContent>
									{systemOptions.map((id) => (
										<SelectItem key={id} value={id}>
											{systems[id]?.name ?? id}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
						</div>
					)}
					<div className="grid gap-1.5">
						<Label>
							<Trans>Monitors</Trans>
						</Label>
						<div className="max-h-72 overflow-auto border rounded-md divide-y">
							{candidates.length === 0 && (
								<p className="p-3 text-sm text-muted-foreground">
									<Trans>This system has no monitors yet.</Trans>
								</p>
							)}
							{candidates.map((m) => {
								const other = m.group && m.group !== group?.id
								return (
									<label key={m.id} className="flex items-center gap-3 px-3 py-2 text-sm cursor-pointer">
										<Checkbox
											checked={members.has(m.id)}
											onCheckedChange={(c) =>
												setMembers((cur) => {
													const next = new Set(cur)
													c ? next.add(m.id) : next.delete(m.id)
													return next
												})
											}
										/>
										<span className="truncate">
											{m.name || getMonitorTarget(m)}
											{m.name && <span className="text-muted-foreground"> · {getMonitorTarget(m)}</span>}
										</span>
										<span className="ms-auto text-xs uppercase text-muted-foreground">
											{getMonitorProtocolLabel(m)}
										</span>
										{other && (
											<span className="text-xs text-muted-foreground">
												{members.has(m.id) ? <Trans>moves here</Trans> : <Trans>in another group</Trans>}
											</span>
										)}
									</label>
								)
							})}
						</div>
					</div>
				</div>
				<DialogFooter>
					<Button onClick={save} disabled={saving}>
						{saving && <LoaderCircleIcon className="animate-spin size-4 me-2" />}
						{group ? <Trans>Save group</Trans> : <Trans>Add group</Trans>}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	)
}
