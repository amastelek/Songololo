import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { getPagePath } from "@nanostores/router"
import {
	BellIcon,
	CopyIcon,
	EthernetPortIcon,
	InfoIcon,
	MoreHorizontalIcon,
	NetworkIcon,
	PauseCircleIcon,
	PenBoxIcon,
	PlayCircleIcon,
	Trash2Icon,
	UploadCloudIcon,
} from "lucide-react"
import { lazy, memo, Suspense, useMemo, useRef, useState } from "react"
import { SystemDialog } from "@/components/add-system"
import { AlertDialogContent as AlertsSheetContent, alertsSheetClassName } from "@/components/alerts/alerts-sheet"
import { $router, navigate } from "@/components/router"
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button, buttonVariants } from "@/components/ui/button"
import { Dialog } from "@/components/ui/dialog"
import {
	DropdownMenu,
	DropdownMenuContent,
	DropdownMenuItem,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Sheet, SheetContent } from "@/components/ui/sheet"
import { useToast } from "@/components/ui/use-toast"
import { isReadOnlyUser, pb } from "@/lib/api"
import { SystemStatus } from "@/lib/enums"
import { $alerts } from "@/lib/stores"
import { cn, copyToClipboard, supportsNetworkMonitors } from "@/lib/utils"
import type { SystemRecord } from "@/types"

// loaded on first use so the systems table doesn't pull in the monitor dialog
const SystemInfoSheet = lazy(() => import("@/components/system-info").then((m) => ({ default: m.SystemInfoSheet })))
const SystemInterfacesSheet = lazy(() =>
	import("@/components/system-interfaces").then((m) => ({ default: m.SystemInterfacesSheet }))
)
const SystemAddMonitorDialog = lazy(() =>
	import("@/components/network-monitors-table/monitor-dialog").then((m) => ({ default: m.SystemAddMonitorDialog }))
)

/** Menu item that opens the alerts sheet; the bell is filled when the system has alerts configured. */
const AlertsMenuItem = ({ systemId, onSelect }: { systemId: string; onSelect: () => void }) => {
	const alerts = useStore($alerts)
	const hasSystemAlert = alerts[systemId]?.size > 0
	return (
		<DropdownMenuItem onSelect={onSelect}>
			<BellIcon className={cn("me-2.5 size-4", { "fill-primary": hasSystemAlert })} />
			<Trans>Alerts</Trans>
		</DropdownMenuItem>
	)
}

async function deleteSystem({ id, name }: SystemRecord) {
	await pb.collection("systems").delete(id)
	// leave the dashboard of the system that was just deleted (route param may be the id or legacy name slug)
	const page = $router.get()
	if (page?.route === "system" && (page.params.id === id || page.params.id === name)) {
		navigate(getPagePath($router, "home"))
	}
}

type ActionsButtonProps = {
	system: SystemRecord
	variant?: "ghost" | "outline"
	/** Include an item that opens the alerts sheet (used where no separate alerts button is shown). */
	showAlerts?: boolean
}

export const ActionsButton = memo(({ system, variant = "ghost", showAlerts = false }: ActionsButtonProps) => {
	const [deleteOpen, setDeleteOpen] = useState(false)
	const [editOpen, setEditOpen] = useState(false)
	const editOpened = useRef(false)
	const [alertsOpen, setAlertsOpen] = useState(false)
	const alertsOpened = useRef(false)
	const [addMonitorOpen, setAddMonitorOpen] = useState(false)
	const addMonitorOpened = useRef(false)
	const [interfacesOpen, setInterfacesOpen] = useState(false)
	const interfacesOpened = useRef(false)
	const [infoOpen, setInfoOpen] = useState(false)
	const infoOpened = useRef(false)
	const [updateOpen, setUpdateOpen] = useState(false)
	const { t } = useLingui()
	const { toast } = useToast()
	const { id, status, host, name } = system
	const agentVersion = system.info?.v ?? ""
	const hubVersion = globalThis.BESZEL.HUB_VERSION
	const agentCurrent = agentVersion === hubVersion

	/** has the agent download this hub's agent binary and restart into it */
	async function updateAgent() {
		toast({
			title: t`Updating the agent on ${name}`,
			description: t`It downloads ${hubVersion} from the hub and restarts.`,
		})
		try {
			const res = await pb.send<{ from: string; to: string }>(`/api/beszel/agent/update`, {
				method: "POST",
				query: { system: id },
			})
			toast({
				title: t`Agent updated on ${name}`,
				description: t`${res.from} → ${res.to}. It reconnects in a few seconds.`,
			})
		} catch (e) {
			toast({
				variant: "destructive",
				title: t`Couldn't update the agent on ${name}`,
				description: (e as { message?: string })?.message ?? String(e),
			})
		}
	}
	const canAddMonitor = !isReadOnlyUser() && supportsNetworkMonitors(system)

	return useMemo(() => {
		return (
			<>
				<DropdownMenu>
					<DropdownMenuTrigger asChild>
						<Button variant={variant} size={"icon"}>
							<span className="sr-only">
								<Trans>Open menu</Trans>
							</span>
							<MoreHorizontalIcon className="w-5" />
						</Button>
					</DropdownMenuTrigger>
					<DropdownMenuContent align="end" className="min-w-38">
						{showAlerts && (
							<>
								<AlertsMenuItem
									systemId={id}
									onSelect={() => {
										alertsOpened.current = true
										setAlertsOpen(true)
									}}
								/>
								<DropdownMenuSeparator />
							</>
						)}
						{!isReadOnlyUser() && (
							<DropdownMenuItem
								onSelect={() => {
									editOpened.current = true
									setEditOpen(true)
								}}
							>
								<PenBoxIcon className="me-2.5 size-4" />
								<Trans>Edit</Trans>
							</DropdownMenuItem>
						)}
						<DropdownMenuItem
							className={cn(isReadOnlyUser() && "hidden")}
							onClick={() => {
								pb.collection("systems").update(id, {
									status: status === SystemStatus.Paused ? SystemStatus.Pending : SystemStatus.Paused,
								})
							}}
						>
							{status === SystemStatus.Paused ? (
								<>
									<PlayCircleIcon className="me-2.5 size-4" />
									<Trans>Resume</Trans>
								</>
							) : (
								<>
									<PauseCircleIcon className="me-2.5 size-4" />
									<Trans>Pause</Trans>
								</>
							)}
						</DropdownMenuItem>
						{canAddMonitor && (
							<DropdownMenuItem
								onSelect={() => {
									addMonitorOpened.current = true
									setAddMonitorOpen(true)
								}}
							>
								<NetworkIcon className="me-2.5 size-4" />
								<Trans>Add {{ foo: t`Monitor` }}</Trans>
							</DropdownMenuItem>
						)}
						<DropdownMenuItem
							disabled={status !== SystemStatus.Up}
							onSelect={() => {
								interfacesOpened.current = true
								setInterfacesOpen(true)
							}}
						>
							<EthernetPortIcon className="me-2.5 size-4" />
							<Trans>Interfaces</Trans>
						</DropdownMenuItem>
						<DropdownMenuItem
							disabled={status !== SystemStatus.Up}
							onSelect={() => {
								infoOpened.current = true
								setInfoOpen(true)
							}}
						>
							<InfoIcon className="me-2.5 size-4" />
							<Trans>System information</Trans>
						</DropdownMenuItem>
						{!isReadOnlyUser() && (
							<DropdownMenuItem
								disabled={status !== SystemStatus.Up || agentCurrent}
								onSelect={() => setUpdateOpen(true)}
							>
								<UploadCloudIcon className="me-2.5 size-4" />
								{agentCurrent ? <Trans>Agent is up to date</Trans> : <Trans>Update agent</Trans>}
							</DropdownMenuItem>
						)}
						<DropdownMenuItem onClick={() => copyToClipboard(name)}>
							<CopyIcon className="me-2.5 size-4" />
							<Trans>Copy name</Trans>
						</DropdownMenuItem>
						<DropdownMenuItem onClick={() => copyToClipboard(host)}>
							<CopyIcon className="me-2.5 size-4" />
							<Trans>Copy host</Trans>
						</DropdownMenuItem>
						<DropdownMenuSeparator className={cn(isReadOnlyUser() && "hidden")} />
						<DropdownMenuItem className={cn(isReadOnlyUser() && "hidden")} onSelect={() => setDeleteOpen(true)}>
							<Trash2Icon className="me-2.5 size-4" />
							<Trans>Delete</Trans>
						</DropdownMenuItem>
					</DropdownMenuContent>
				</DropdownMenu>
				{/* alerts sheet */}
				{showAlerts && (
					<Sheet open={alertsOpen} onOpenChange={setAlertsOpen}>
						<SheetContent className={alertsSheetClassName}>
							{alertsOpened.current && <AlertsSheetContent system={system} />}
						</SheetContent>
					</Sheet>
				)}
				{/* edit dialog */}
				<Dialog open={editOpen} onOpenChange={setEditOpen}>
					{editOpened.current && <SystemDialog system={system} setOpen={setEditOpen} />}
				</Dialog>
				{/* add network monitor dialog */}
				{canAddMonitor && addMonitorOpened.current && (
					<Suspense fallback={null}>
						<SystemAddMonitorDialog systemId={id} open={addMonitorOpen} setOpen={setAddMonitorOpen} />
					</Suspense>
				)}
				{/* host network interfaces */}
				{interfacesOpened.current && (
					<Suspense fallback={null}>
						<SystemInterfacesSheet system={system} open={interfacesOpen} setOpen={setInterfacesOpen} />
					</Suspense>
				)}
				{/* host system information (fastfetch) */}
				{infoOpened.current && (
					<Suspense fallback={null}>
						<SystemInfoSheet system={system} open={infoOpen} setOpen={setInfoOpen} />
					</Suspense>
				)}
				{/* agent update */}
				<AlertDialog open={updateOpen} onOpenChange={setUpdateOpen}>
					<AlertDialogContent>
						<AlertDialogHeader>
							<AlertDialogTitle>
								<Trans>Update the agent on {name}?</Trans>
							</AlertDialogTitle>
							<AlertDialogDescription>
								<Trans>
									The agent downloads version {hubVersion} from this hub (it runs {agentVersion} now), checks it,
									replaces itself and restarts. The system shows down for a few seconds.
								</Trans>
							</AlertDialogDescription>
						</AlertDialogHeader>
						<AlertDialogFooter>
							<AlertDialogCancel>
								<Trans>Cancel</Trans>
							</AlertDialogCancel>
							<AlertDialogAction onClick={() => updateAgent()}>
								<Trans>Update</Trans>
							</AlertDialogAction>
						</AlertDialogFooter>
					</AlertDialogContent>
				</AlertDialog>
				{/* deletion dialog */}
				<AlertDialog open={deleteOpen} onOpenChange={(open) => setDeleteOpen(open)}>
					<AlertDialogContent>
						<AlertDialogHeader>
							<AlertDialogTitle>
								<Trans>Are you sure you want to delete {name}?</Trans>
							</AlertDialogTitle>
							<AlertDialogDescription>
								<Trans>
									This action cannot be undone. This will permanently delete all current records for {name} from the
									database.
								</Trans>
							</AlertDialogDescription>
						</AlertDialogHeader>
						<AlertDialogFooter>
							<AlertDialogCancel>
								<Trans>Cancel</Trans>
							</AlertDialogCancel>
							<AlertDialogAction
								className={cn(buttonVariants({ variant: "destructive" }))}
								onClick={() => deleteSystem(system)}
							>
								<Trans>Continue</Trans>
							</AlertDialogAction>
						</AlertDialogFooter>
					</AlertDialogContent>
				</AlertDialog>
			</>
		)
	}, [
		id,
		status,
		host,
		name,
		system,
		t,
		deleteOpen,
		editOpen,
		alertsOpen,
		addMonitorOpen,
		interfacesOpen,
		infoOpen,
		updateOpen,
		agentVersion,
		canAddMonitor,
		variant,
		showAlerts,
	])
})
