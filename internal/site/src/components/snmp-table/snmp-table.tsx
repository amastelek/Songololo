import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import {
	flexRender,
	getCoreRowModel,
	getFilteredRowModel,
	getPaginationRowModel,
	getSortedRowModel,
	type Row,
	type Table as TableType,
	useReactTable,
} from "@tanstack/react-table"
import { LoaderCircleIcon, PlusIcon, RadarIcon } from "lucide-react"
import { listenKeys } from "nanostores"
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react"
import { FeatureGate, FeatureSwitch } from "@/components/feature-switch"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import { TableFilterInput, TableSettingsMenu, useTableSettings } from "@/components/ui/data-table-settings"
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { isReadOnlyUser, pb } from "@/lib/api"
import { snmpKind, snmpNodeListFields } from "@/lib/snmp"
import { $allSystemsById } from "@/lib/stores"
import { matchesTableFilter } from "@/lib/utils"
import type { SnmpNodeRecord } from "@/types"
import { SnmpDeviceDialog } from "./device-dialog"
import { SnmpDiscoveryDialog } from "./discovery-dialog"
import { SnmpNodeSheet } from "./node-sheet"
import { snmpNodeCols, snmpStatusLabel } from "./snmp-table-columns"

/** SNMP nodes polled by one agent (system page) or by all agents */
export default function SnmpTable({ systemId }: { systemId?: string }) {
	return (
		<FeatureGate name="snmp" title={<Trans>SNMP Nodes</Trans>}>
			<SnmpTableInner systemId={systemId} />
		</FeatureGate>
	)
}

function SnmpTableInner({ systemId }: { systemId?: string }) {
	const [data, setData] = useState<SnmpNodeRecord[] | undefined>(undefined)
	const [globalFilter, setGlobalFilter] = useState("")
	const [addOpen, setAddOpen] = useState(false)
	const [discoverOpen, setDiscoverOpen] = useState(false)
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()
	const tableSettings = useTableSettings({
		colsKey: "snmpCols",
		sortKey: systemId ? "snmpSortModeSystem" : "snmpSortMode",
		defaultSort: [{ id: systemId ? "name" : "system", desc: false }],
		onSortingChange: resetPageIndex,
	})

	const fetchData = useCallback((forSystem?: string) => {
		return pb
			.collection<SnmpNodeRecord>("snmp_nodes")
			.getFullList({
				fields: snmpNodeListFields,
				filter: forSystem ? pb.filter("system={:system}", { system: forSystem }) : undefined,
				requestKey: `snmp-nodes-${forSystem ?? "all"}`,
			})
			.then((items) => {
				setData((cur) => (forSystem ? [...(cur ?? []).filter((n) => n.system !== forSystem), ...items] : items))
			})
			.catch((e) => {
				if (!e?.isAbort) console.error(e)
			})
	}, [])

	useEffect(() => {
		// The hub replaces an agent's node snapshot on every update
		const initialLoad = fetchData(systemId)
		if (systemId) {
			return listenKeys($allSystemsById, [systemId], () => fetchData(systemId))
		}
		return $allSystemsById.listen((value, oldValue, changedId) => {
			const cur = value[changedId]?.info
			const old = oldValue[changedId]?.info
			if (oldValue[changedId] && (cur?.snmp || old?.snmp)) {
				initialLoad.then(() => fetchData(changedId))
			}
		})
	}, [systemId])

	const refresh = useCallback(() => {
		// the agent polls new devices right away; give it a moment before reloading
		setTimeout(() => fetchData(systemId), 2500)
	}, [systemId])

	const columns = useMemo(() => snmpNodeCols.filter((col) => !(systemId && col.id === "system")), [systemId])

	// One physical switch or router can be polled at several IPs and show up as several rows.
	// Fold those together by chassis serial (preferred) or base/bridge MAC, keeping the most
	// recently polled row and listing the other IPs on it.
	const dedupedData = useMemo(() => {
		if (!data) return undefined
		const groups = new Map<string, SnmpNodeRecord[]>()
		const order: string[] = []
		for (const n of data) {
			// only fold within the same agent, and only on a real identity key
			const key = n.serial ? `s:${n.system}:${n.serial}` : n.base_mac ? `m:${n.system}:${n.base_mac}` : `id:${n.id}`
			if (!groups.has(key)) {
				groups.set(key, [])
				order.push(key)
			}
			groups.get(key)?.push(n)
		}
		return order.map((key) => {
			const members = groups.get(key) ?? []
			if (members.length === 1) return members[0]
			// prefer the freshest poll as the representative; list the rest's hosts
			const [rep, ...rest] = [...members].sort((a, b) => (b.polled ?? 0) - (a.polled ?? 0))
			const alts = [...new Set(rest.map((m) => m.host).filter((h) => h && h !== rep.host))].sort()
			return alts.length ? { ...rep, _altHosts: alts } : rep
		})
	}, [data])

	const table = useReactTable({
		data: dedupedData ?? [],
		columns,
		getCoreRowModel: getCoreRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getFilteredRowModel: getFilteredRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		autoResetPageIndex: false,
		onPaginationChange,
		onSortingChange: tableSettings.onSortingChange,
		onColumnVisibilityChange: tableSettings.onColumnVisibilityChange,
		defaultColumn: { sortUndefined: "last", size: 100, minSize: 0 },
		state: {
			sorting: tableSettings.sorting,
			columnVisibility: tableSettings.columnVisibility,
			globalFilter,
			pagination,
		},
		onGlobalFilterChange: (value) => {
			setGlobalFilter(value)
			resetPageIndex()
		},
		globalFilterFn: (row, _columnId, filterValue) => {
			const n = row.original
			return matchesTableFilter(
				filterValue,
				$allSystemsById.get()[n.system]?.name,
				n.name,
				n.host,
				n.sysName,
				n.model,
				n.vendor,
				n.location,
				n.profiles,
				snmpKind(n),
				n.status,
				snmpStatusLabel(n.status)
			)
		},
	})

	const rows = table.getRowModel().rows
	const visibleColumns = table.getVisibleLeafColumns()
	const system = systemId ? $allSystemsById.get()[systemId] : undefined
	const canEdit = !isReadOnlyUser()

	// on a system page, only show the card for agents with the SNMP poller
	if (systemId && !data?.length && !system?.info?.snc) {
		return null
	}

	const actions = canEdit && (
		<>
			<Button variant="outline" size="sm" className="h-9" onClick={() => setDiscoverOpen(true)}>
				<RadarIcon className="size-4 me-1.5" />
				<Trans>Discover</Trans>
			</Button>
			<Button variant="outline" size="sm" className="h-9" onClick={() => setAddOpen(true)}>
				<PlusIcon className="size-4 me-1.5" />
				<Trans>Add device</Trans>
			</Button>
		</>
	)
	const dialogs = canEdit && (
		<>
			<SnmpDeviceDialog open={addOpen} setOpen={setAddOpen} systemId={systemId} onSaved={refresh} />
			<SnmpDiscoveryDialog open={discoverOpen} setOpen={setDiscoverOpen} systemId={systemId} onAdded={refresh} />
		</>
	)

	if (data?.length === 0) {
		return (
			<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="p-0 px-2 sm:px-1">
					<div className="flex flex-wrap gap-3 items-end">
						<div>
							<CardTitle className="mb-2 flex items-center gap-3">
								<Trans>SNMP Nodes</Trans>
								<FeatureSwitch name="snmp" />
							</CardTitle>
							<CardDescription>
								<Trans>No SNMP devices yet. Add a device or run a discovery to have the agent poll it.</Trans>
							</CardDescription>
						</div>
						<div className="flex gap-2 ms-auto">{actions}</div>
					</div>
				</CardHeader>
				{dialogs}
			</Card>
		)
	}

	return (
		<Card className="@container w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-3 sm:mb-4">
				<div className="grid md:flex gap-x-5 gap-y-3 w-full items-end">
					<div className="px-2 sm:px-1">
						<CardTitle className="mb-2 flex items-center gap-3">
							<Trans>SNMP Nodes</Trans>
							<FeatureSwitch name="snmp" />
						</CardTitle>
						<CardDescription className="flex">
							<Trans>Click on a node to view its readings, interfaces and energy.</Trans>
						</CardDescription>
					</div>
					<div className="flex flex-wrap gap-2 ms-auto w-full md:w-auto">
						{actions}
						<TableFilterInput value={globalFilter} onChange={table.setGlobalFilter} />
						<TableSettingsMenu table={table} />
					</div>
				</div>
			</CardHeader>
			<div className="rounded-md">
				<NodesTable
					table={table}
					rows={rows}
					colLength={visibleColumns.length}
					visibleColumnsKey={visibleColumns.map((c) => c.id).join(",")}
					data={data}
					onChanged={refresh}
				/>
			</div>
			<DataTablePagination table={table} showSelected={false} />
			{dialogs}
		</Card>
	)
}

const NodesTable = memo(function NodesTable({
	table,
	rows,
	colLength,
	visibleColumnsKey,
	data,
	onChanged,
}: {
	table: TableType<SnmpNodeRecord>
	rows: Row<SnmpNodeRecord>[]
	colLength: number
	visibleColumnsKey: string
	data: SnmpNodeRecord[] | undefined
	onChanged: () => void
}) {
	const activeNode = useRef<SnmpNodeRecord | null>(null)
	const [sheetOpen, setSheetOpen] = useState(false)
	const openSheet = (node: SnmpNodeRecord) => {
		activeNode.current = node
		setSheetOpen(true)
	}

	return (
		<div className="max-w-full relative overflow-auto border rounded-md">
			<table className="text-sm w-full h-full text-nowrap">
				<TableHeader className="sticky top-0 z-50 w-full border-b-2">
					{table.getHeaderGroups().map((headerGroup) => (
						<tr key={headerGroup.id}>
							{headerGroup.headers.map((header) => (
								<TableHead className="px-2" key={header.id} style={{ width: header.getSize() }}>
									{header.isPlaceholder ? null : flexRender(header.column.columnDef.header, header.getContext())}
								</TableHead>
							))}
						</tr>
					))}
				</TableHeader>
				<TableBody>
					{rows.length ? (
						rows.map((row) => (
							<NodeRow key={row.id} row={row} openSheet={openSheet} visibleColumnsKey={visibleColumnsKey} />
						))
					) : (
						<TableRow>
							<TableCell colSpan={colLength} className="h-37 text-center pointer-events-none">
								{data ? <Trans>No results.</Trans> : <LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto" />}
							</TableCell>
						</TableRow>
					)}
				</TableBody>
			</table>
			<SnmpNodeSheet sheetOpen={sheetOpen} setSheetOpen={setSheetOpen} activeNode={activeNode} onChanged={onChanged} />
		</div>
	)
})

const NodeRow = memo(function NodeRow({
	row,
	openSheet,
	visibleColumnsKey: _visibleColumnsKey,
}: {
	row: Row<SnmpNodeRecord>
	openSheet: (node: SnmpNodeRecord) => void
	visibleColumnsKey: string
}) {
	return (
		<TableRow className="cursor-pointer transition-opacity" onClick={() => openSheet(row.original)}>
			{row.getVisibleCells().map((cell) => (
				<TableCell key={cell.id} className="py-0 ps-4.5" style={{ height: 54, width: cell.column.getSize() }}>
					{flexRender(cell.column.columnDef.cell, cell.getContext())}
				</TableCell>
			))}
		</TableRow>
	)
})

/** Re-exported for the lazy loader on system pages */
export function useHasSnmp(systemId: string) {
	const systems = useStore($allSystemsById)
	return !!systems[systemId]?.info?.snc
}
