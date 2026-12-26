import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import type { ColumnDef } from "@tanstack/react-table"
import {
	ActivityIcon,
	ArrowDownUpIcon,
	ChartLineIcon,
	ClockIcon,
	CpuIcon,
	FileTextIcon,
	LoaderCircleIcon,
	MemoryStickIcon,
	NetworkIcon,
	PlugZapIcon,
	RouterIcon,
	ServerIcon,
	TagIcon,
	ThermometerIcon,
	UsersIcon,
	ZapIcon,
} from "lucide-react"
import { useState } from "react"
import { DeviceTypeIcon } from "@/components/snmp-table/device-type"
import { LocationIcon } from "@/components/snmp-table/node-location"
import { PolledAgo } from "@/components/snmp-table/polled-ago"
import { NodeTrafficDialog } from "@/components/snmp-table/node-traffic-dialog"
import { DeviceWebLink } from "@/components/device-web-link"
import { sortableHeader } from "@/components/ui/data-table-settings"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { useStandIn } from "@/lib/pollers"
import { deviceTypeLabels, formatBps, formatKwh, formatWatts, snmpDeviceType, snmpKind } from "@/lib/snmp"
import { $allSystemsById } from "@/lib/stores"
import { cn, decimalString, hourWithSeconds, secondsToUptimeString } from "@/lib/utils"
import type { SnmpNodeRecord } from "@/types"
import { Badge } from "../ui/badge"

const statusOrder: Record<string, number> = { down: 0, up: 1, pending: 2 }

export function snmpStatusLabel(status: string): string {
	switch (status) {
		case "up":
			return t`Up`
		case "down":
			return t`Down`
		case "pending":
			return t`Pending`
		default:
			return status || t`Unknown`
	}
}

/** the status; hover for how long ago the device was polled, and what went wrong */
export function SnmpStatusBadge({ status, error, polled }: { status: string; error?: string; polled?: number }) {
	const badge = (
		<Badge variant="outline" className="dark:border-white/12">
			<span
				className={cn("size-2 me-1.5 rounded-full", {
					"bg-green-500": status === "up" && !error,
					"bg-yellow-500": (status === "up" && !!error) || status === "pending",
					"bg-red-500": status === "down",
				})}
			></span>
			{snmpStatusLabel(status)}
		</Badge>
	)
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<span className="inline-flex">{badge}</span>
			</TooltipTrigger>
			<TooltipContent className="max-w-sm text-xs">
				<PolledAgo polled={polled} />
				{error && <div className="text-amber-600 dark:text-amber-400 break-words">{error}</div>}
			</TooltipContent>
		</Tooltip>
	)
}

const notAvailable = <span className="ms-1.5 text-muted-foreground">-</span>

/** Name cell: agent icon (hover → agent), documentation (PDF) icon, location pin (hover → where), and the node name/link. */
function NameCell({ node }: { node: SnmpNodeRecord }) {
	const allSystems = useStore($allSystemsById)
	const agentName = allSystems[node.system]?.name ?? ""
	const standIn = useStandIn(node.system)
	const standInName = standIn ? (allSystems[standIn]?.name ?? "") : ""
	const [busy, setBusy] = useState(false)
	const makeDoc = async (e: React.MouseEvent) => {
		e.stopPropagation()
		if (busy) return
		setBusy(true)
		try {
			const { generateNodeDoc } = await import("@/lib/node-doc")
			await generateNodeDoc(node, agentName)
		} finally {
			setBusy(false)
		}
	}
	return (
		<div className="ms-1 flex items-center gap-1.5 min-w-0">
			<Tooltip>
				<TooltipTrigger asChild>
					<span
						className={cn("shrink-0 cursor-default", standInName ? "text-amber-600 dark:text-amber-400" : "text-muted-foreground")}
						aria-label={standInName || agentName}
					>
						<ServerIcon className="size-4" />
					</span>
				</TooltipTrigger>
				<TooltipContent>
					{standInName ? (
						<Trans>
							Polled by {standInName} while {agentName} is down
						</Trans>
					) : (
						<Trans>Polled by {agentName}</Trans>
					)}
				</TooltipContent>
			</Tooltip>
			<Tooltip>
				<TooltipTrigger asChild>
					<button
						type="button"
						onClick={makeDoc}
						className="text-muted-foreground hover:text-foreground transition-colors shrink-0 p-0.5 -m-0.5 rounded disabled:opacity-50"
						disabled={busy}
						aria-label={t`Download documentation PDF`}
					>
						{busy ? <LoaderCircleIcon className="size-4 animate-spin" /> : <FileTextIcon className="size-4" />}
					</button>
				</TooltipTrigger>
				<TooltipContent>
					<Trans>Documentation PDF</Trans>
				</TooltipContent>
			</Tooltip>
			<LocationIcon location={node.location} />
			<div className="xl:max-w-52 flex flex-col min-w-0 leading-tight">
				<span className="truncate">{node.name}</span>
				<div className="flex items-center gap-1 min-w-0">
					<DeviceWebLink host={node.host} className="text-xs text-muted-foreground truncate" />
					{node._altHosts?.length ? (
						<Tooltip>
							<TooltipTrigger asChild>
								<span className="text-[0.65rem] text-muted-foreground/80 shrink-0 cursor-default">
									+{node._altHosts.length}
								</span>
							</TooltipTrigger>
							<TooltipContent>
								<Trans>Also reachable at</Trans>: {node._altHosts.join(", ")}
							</TooltipContent>
						</Tooltip>
					) : null}
				</div>
			</div>
		</div>
	)
}

/** Traffic cell: in/out rates plus a graph icon that opens the node's 24h traffic chart. */
function TrafficCell({ node }: { node: SnmpNodeRecord }) {
	const [open, setOpen] = useState(false)
	if (!node.ifTotal) return notAvailable
	return (
		<div className="ms-1 flex items-center gap-2">
			<div className="flex flex-col leading-tight tabular-nums text-xs">
				<span>↓ {formatBps(node.netIn)}</span>
				<span>↑ {formatBps(node.netOut)}</span>
			</div>
			<button
				type="button"
				onClick={(e) => {
					e.stopPropagation()
					setOpen(true)
				}}
				className="text-muted-foreground hover:text-foreground transition-colors p-1 -m-1 rounded"
				title={t`24-hour traffic graph`}
				aria-label={t`24-hour traffic graph`}
			>
				<ChartLineIcon className="size-4" />
			</button>
			{open && <NodeTrafficDialog node={node} open={open} onOpenChange={setOpen} />}
		</div>
	)
}

function pct(v?: number) {
	if (v === undefined || v === null) return notAvailable
	return <span className="ms-1 tabular-nums">{`${decimalString(v, v >= 10 ? 1 : 2)}%`}</span>
}

export const snmpNodeCols: ColumnDef<SnmpNodeRecord>[] = [
	{
		id: "name",
		enableHiding: false,
		sortingFn: (a, b) => a.original.name.localeCompare(b.original.name),
		accessorFn: (record) => record.name,
		meta: { label: () => t`Name`, Icon: RouterIcon },
		header: sortableHeader,
		cell: ({ row }) => <NameCell node={row.original} />,
	},
	{
		id: "status",
		accessorFn: (record) => record.status,
		sortingFn: (a, b) => (statusOrder[a.original.status] ?? 9) - (statusOrder[b.original.status] ?? 9),
		meta: { label: () => t`Status`, Icon: ActivityIcon },
		header: sortableHeader,
		cell: ({ row }) => <SnmpStatusBadge status={row.original.status} error={row.original.error} polled={row.original.polled} />,
	},
	{
		id: "kind",
		accessorFn: (record) => {
			const type = snmpDeviceType(record)
			return `${type ? deviceTypeLabels[type]?.() : ""} ${snmpKind(record)} ${record.model}`
		},
		meta: { label: () => t`Device`, Icon: TagIcon },
		header: sortableHeader,
		cell: ({ row }) => {
			const n = row.original
			const type = snmpDeviceType(n)
			const kind = snmpKind(n)
			const typeLabel = type ? (deviceTypeLabels[type]?.() ?? "") : ""
			const primary = n.model || kind || "-"
			// subtitle: always the type, plus the kind/family when it isn't already the primary
			// line or the type — so every unit of a family reads the same ("Cooling · Liebert")
			const sub = [typeLabel, kind && kind.toLowerCase() !== primary.toLowerCase() && kind.toLowerCase() !== typeLabel.toLowerCase() ? kind : ""]
				.filter(Boolean)
				.join(" · ")
			return (
				<div className="ms-1.5 flex items-center gap-2.5 min-w-0 max-w-64">
					<DeviceTypeIcon type={type} />
					<div className="flex flex-col min-w-0 leading-tight">
						<span className="truncate">{primary}</span>
						{sub && <span className="text-xs text-muted-foreground truncate">{sub}</span>}
					</div>
				</div>
			)
		},
	},
	{
		id: "net",
		accessorFn: (record) => (record.netIn || 0) + (record.netOut || 0),
		invertSorting: true,
		meta: { label: () => t`Traffic`, Icon: ArrowDownUpIcon },
		header: sortableHeader,
		cell: ({ row }) => <TrafficCell node={row.original} />,
	},
	{
		id: "ports",
		accessorFn: (record) => record.ifUp,
		invertSorting: true,
		meta: { label: () => t`Ports up`, Icon: NetworkIcon },
		header: sortableHeader,
		cell: ({ row }) =>
			row.original.ifTotal ? (
				<span className="ms-1 tabular-nums">
					{row.original.ifUp}
					<span className="text-muted-foreground"> / {row.original.ifTotal}</span>
				</span>
			) : (
				notAvailable
			),
	},
	{
		id: "cpu",
		accessorFn: (record) => record.summary?.cpu,
		invertSorting: true,
		meta: { label: () => t`CPU`, Icon: CpuIcon },
		header: sortableHeader,
		cell: ({ row }) => pct(row.original.summary?.cpu),
	},
	{
		id: "memory",
		accessorFn: (record) => record.summary?.mem,
		invertSorting: true,
		meta: { label: () => t`Memory`, Icon: MemoryStickIcon },
		header: sortableHeader,
		cell: ({ row }) => pct(row.original.summary?.mem),
	},
	{
		id: "temp",
		accessorFn: (record) => record.summary?.temp,
		invertSorting: true,
		meta: { label: () => t`Temp`, Icon: ThermometerIcon },
		header: sortableHeader,
		cell: ({ row }) => {
			const v = row.original.summary?.temp
			return v === undefined ? notAvailable : <span className="ms-1 tabular-nums">{decimalString(v, 1)} °C</span>
		},
	},
	{
		id: "power",
		accessorFn: (record) => record.summary?.power,
		invertSorting: true,
		meta: { label: () => t`Power`, Icon: ZapIcon },
		header: sortableHeader,
		cell: ({ row }) => {
			const s = row.original.summary
			if (s?.power === undefined && s?.energy === undefined) return notAvailable
			return (
				<div className="ms-1 flex flex-col leading-tight tabular-nums">
					<span>{formatWatts(s?.power)}</span>
					{s?.energy !== undefined && <span className="text-xs text-muted-foreground">{formatKwh(s.energy, 0)}</span>}
				</div>
			)
		},
	},
	{
		id: "poe",
		accessorFn: (record) => record.summary?.poeUsed,
		invertSorting: true,
		meta: { label: () => "PoE", Icon: PlugZapIcon },
		header: sortableHeader,
		cell: ({ row }) => {
			const s = row.original.summary
			if (s?.poeUsed === undefined) return notAvailable
			return (
				<span className="ms-1 tabular-nums">
					{formatWatts(s.poeUsed)}
					{s.poeBudget !== undefined && <span className="text-muted-foreground"> / {formatWatts(s.poeBudget)}</span>}
				</span>
			)
		},
	},
	{
		id: "clients",
		accessorFn: (record) => record.summary?.clients,
		invertSorting: true,
		meta: { label: () => t`Clients`, Icon: UsersIcon },
		header: sortableHeader,
		cell: ({ row }) => {
			const v = row.original.summary?.clients
			return v === undefined ? notAvailable : <span className="ms-1 tabular-nums">{v}</span>
		},
	},
	{
		id: "uptime",
		accessorFn: (record) => record.uptime,
		invertSorting: true,
		meta: { label: () => t`Uptime`, Icon: ClockIcon },
		header: sortableHeader,
		cell: ({ row }) =>
			row.original.uptime ? (
				<span className="ms-1 tabular-nums">{secondsToUptimeString(row.original.uptime)}</span>
			) : (
				notAvailable
			),
	},
	{
		id: "polled",
		accessorFn: (record) => record.polled,
		invertSorting: true,
		meta: { label: () => t`Polled`, Icon: ClockIcon },
		header: sortableHeader,
		cell: ({ row }) =>
			row.original.polled ? (
				<span className="ms-1 tabular-nums text-muted-foreground">{hourWithSeconds(new Date(row.original.polled).toISOString())}</span>
			) : (
				notAvailable
			),
	},
]
