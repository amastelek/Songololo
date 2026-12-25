import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { LoaderCircleIcon, PencilIcon, PlusIcon, RadarIcon, Trash2Icon } from "lucide-react"
import { useCallback, useEffect, useMemo, useState } from "react"
import { DeviceWebLink } from "@/components/device-web-link"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Switch } from "@/components/ui/switch"
import { useToast } from "@/components/ui/use-toast"
import { isReadOnlyUser, pb } from "@/lib/api"
import { $pollers } from "@/lib/pollers"
import { $allSystemsById } from "@/lib/stores"
import type { SnmpDeviceRecord } from "@/types"
import { SnmpDeviceDialog } from "./device-dialog"
import { SnmpDiscoveryDialog } from "./discovery-dialog"

const deviceFields =
	"id,system,name,host,port,version,community,user,authProto,privProto,context,interval,timeout,modbusUnit,modbusReg,modbusType,modbusScale,skipInterfaces,labels,enabled,notes"

/** The configured SNMP devices (poll targets), with edit, enable and delete */
export default function SnmpDevicesList() {
	const { t } = useLingui()
	const { toast } = useToast()
	const systems = useStore($allSystemsById)
	const { standby } = useStore($pollers)
	const [devices, setDevices] = useState<SnmpDeviceRecord[] | undefined>()
	const [filter, setFilter] = useState("")
	const [edit, setEdit] = useState<SnmpDeviceRecord | null>(null)
	const [dialogOpen, setDialogOpen] = useState(false)
	const [discoverOpen, setDiscoverOpen] = useState(false)
	const canEdit = !isReadOnlyUser()

	const load = useCallback(() => {
		pb.collection<SnmpDeviceRecord>("snmp_devices")
			.getFullList({ fields: deviceFields, sort: "name", requestKey: "snmp-devices" })
			.then(setDevices)
			.catch((e) => {
				if (!e?.isAbort) console.error(e)
			})
	}, [])
	useEffect(load, [])

	const shown = useMemo(() => {
		const f = filter.toLowerCase()
		return (devices ?? []).filter(
			(d) =>
				!f ||
				d.name.toLowerCase().includes(f) ||
				d.host.toLowerCase().includes(f) ||
				(systems[d.system]?.name ?? "").toLowerCase().includes(f) ||
				d.notes?.toLowerCase().includes(f)
		)
	}, [devices, filter, systems])

	async function toggle(d: SnmpDeviceRecord, enabled: boolean) {
		try {
			await pb.collection("snmp_devices").update(d.id, { enabled })
			setDevices((cur) => cur?.map((x) => (x.id === d.id ? { ...x, enabled } : x)))
		} catch (e) {
			toast({ title: t`Failed to save device`, description: (e as Error)?.message, variant: "destructive" })
		}
	}

	async function remove(d: SnmpDeviceRecord) {
		if (!confirm(t`Delete ${d.name}? The agent stops polling it.`)) return
		try {
			await pb.collection("snmp_devices").delete(d.id)
			setDevices((cur) => cur?.filter((x) => x.id !== d.id))
		} catch (e) {
			toast({ title: t`Failed to delete device`, description: (e as Error)?.message, variant: "destructive" })
		}
	}

	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-3 sm:mb-4">
				<div className="grid md:flex gap-x-5 gap-y-3 w-full items-end">
					<div className="px-2 sm:px-1">
						<CardTitle className="mb-2">
							<Trans>SNMP Devices</Trans>
						</CardTitle>
						<CardDescription>
							<Trans>Poll targets and the agent that polls each one. A device that several agents have is polled by the first, the others are its backup.</Trans>
						</CardDescription>
					</div>
					<div className="flex flex-wrap gap-2 ms-auto w-full md:w-auto">
						{canEdit && (
							<>
								<Button variant="outline" size="sm" className="h-9" onClick={() => setDiscoverOpen(true)}>
									<RadarIcon className="size-4 me-1.5" />
									<Trans>Discover</Trans>
								</Button>
								<Button
									variant="outline"
									size="sm"
									className="h-9"
									onClick={() => {
										setEdit(null)
										setDialogOpen(true)
									}}
								>
									<PlusIcon className="size-4 me-1.5" />
									<Trans>Add device</Trans>
								</Button>
							</>
						)}
						<Input className="h-9 w-full md:w-56" placeholder={t`Filter...`} value={filter} onChange={(e) => setFilter(e.target.value)} />
					</div>
				</div>
			</CardHeader>
			<div className="overflow-x-auto border rounded-md">
				<table className="w-full text-sm text-nowrap">
					<thead>
						<tr className="border-b-2 text-left text-muted-foreground">
							<th className="px-3 py-2 font-medium">
								<Trans>Name</Trans>
							</th>
							<th className="px-3 py-2 font-medium">Host</th>
							<th className="px-3 py-2 font-medium">
								<Trans>Agent</Trans>
							</th>
							<th className="px-3 py-2 font-medium">
								<Trans>Protocol</Trans>
							</th>
							<th className="px-3 py-2 font-medium">
								<Trans>Interval</Trans>
							</th>
							<th className="px-3 py-2 font-medium">
								<Trans>Notes</Trans>
							</th>
							<th className="px-3 py-2 font-medium">
								<Trans>Enabled</Trans>
							</th>
							<th />
						</tr>
					</thead>
					<tbody>
						{!devices && (
							<tr>
								<td colSpan={8} className="h-24 text-center">
									<LoaderCircleIcon className="animate-spin size-8 opacity-60 mx-auto" />
								</td>
							</tr>
						)}
						{devices && !shown.length && (
							<tr>
								<td colSpan={8} className="h-24 text-center text-muted-foreground">
									<Trans>No devices.</Trans>
								</td>
							</tr>
						)}
						{shown.map((d) => (
							<tr key={d.id} className="border-b last:border-0">
								<td className="px-3 py-2 font-medium">{d.name}</td>
								<td className="px-3 py-2 font-mono text-xs">
									<DeviceWebLink host={d.host} />
									{d.port ? `:${d.port}` : ""}
								</td>
								<td className="px-3 py-2">
									{systems[d.system]?.name ?? d.system}
									{d.enabled && standby[d.id] && (
										<span className="text-muted-foreground"> · {t`backup for ${systems[standby[d.id]]?.name ?? ""}`}</span>
									)}
								</td>
								<td className="px-3 py-2">{d.version === "modbus" ? "Modbus TCP" : `v${d.version}`}</td>
								<td className="px-3 py-2">{d.interval || 60}s</td>
								<td className="px-3 py-2 max-w-64 truncate text-muted-foreground" title={d.notes}>
									{d.notes}
								</td>
								<td className="px-3 py-2">
									<Switch checked={d.enabled} disabled={!canEdit} onCheckedChange={(c) => toggle(d, c)} />
								</td>
								<td className="px-3 py-1 text-end">
									{canEdit && (
										<div className="flex gap-1 justify-end">
											<Button
												variant="ghost"
												size="icon"
												aria-label={t`Edit`}
												onClick={() => {
													setEdit(d)
													setDialogOpen(true)
												}}
											>
												<PencilIcon className="size-4" />
											</Button>
											<Button variant="ghost" size="icon" aria-label={t`Delete`} onClick={() => remove(d)}>
												<Trash2Icon className="size-4" />
											</Button>
										</div>
									)}
								</td>
							</tr>
						))}
					</tbody>
				</table>
			</div>
			{canEdit && (
				<>
					<SnmpDeviceDialog open={dialogOpen} setOpen={setDialogOpen} device={edit} onSaved={load} />
					<SnmpDiscoveryDialog open={discoverOpen} setOpen={setDiscoverOpen} onAdded={load} />
				</>
			)}
		</Card>
	)
}
