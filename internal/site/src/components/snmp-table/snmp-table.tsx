import { Trans, useLingui } from "@lingui/react/macro"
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
	type SortingState,
} from "@tanstack/react-table"
import { FileDownIcon, LoaderCircleIcon, PlusIcon, RadarIcon } from "lucide-react"
import { listenKeys } from "nanostores"
import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react"
import { FeatureGate, FeatureSwitch } from "@/components/feature-switch"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { DataTablePagination, usePagination } from "@/components/ui/data-table-pagination"
import { TableFilterInput, TableSettingsMenu, useTableSettings } from "@/components/ui/data-table-settings"
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { isReadOnlyUser, pb } from "@/lib/api"
import { type LocationFilter, NO_LOCATION_FILTER, matchesLocation } from "@/lib/snmp-location"
import { snmpKind, snmpNodeListFields } from "@/lib/snmp"
import { $allSystemsById } from "@/lib/stores"
import { foldSnmpDuplicates } from "@/lib/snmp-dedup"
import { useToast } from "@/components/ui/use-toast"
import { deviceTypeLabels } from "@/lib/snmp"
import { matchesTableFilter, useBrowserStorage } from "@/lib/utils"
import type { SnmpNodeRecord } from "@/types"
import { CategorySliders, categoryOf } from "./category-sliders"
import { SnmpDeviceDialog } from "./device-dialog"
import { SnmpDiscoveryDialog } from "./discovery-dialog"
import { LocationChips, LocationFilterMenu } from "./node-location"
import { SnmpNodeSheet } from "./node-sheet"
import { snmpNodeCols, snmpStatusLabel } from "./snmp-table-columns"

/** SNMP nodes polled by one agent (system page) or by all agents */
export default function SnmpTable({ systemId }: { systemId?: string }) {
	return (
		<FeatureGate name="snmp" title={<Trans>SNMP Nodes</Trans>} what={<Trans>Polling</Trans>}>
			<SnmpTableInner systemId={systemId} />
		</FeatureGate>
	)
}

function SnmpTableInner({ systemId }: { systemId?: string }) {
	const { t } = useLingui()
	const { toast } = useToast()
	const [makingPdf, setMakingPdf] = useState(false)
	const [data, setData] = useState<SnmpNodeRecord[] | undefined>(undefined)
	const [globalFilter, setGlobalFilter] = useState("")
	const [addOpen, setAddOpen] = useState(false)
	const [discoverOpen, setDiscoverOpen] = useState(false)
	const { pagination, onPaginationChange, resetPageIndex } = usePagination()
	const tableSettings = useTableSettings({
		colsKey: "snmpCols",
		sortKey: systemId ? "snmpSortModeSystem" : "snmpSortMode",
		defaultSort: [{ id: systemId ? "name" : "system", desc: false }],
	})
	// always opens on the busiest devices: a changed sort isn't kept for the next visit.
	// ("net" inverts its sorting, so ascending is the most traffic first)
	const [sorting, setSorting] = useState<SortingState>([{ id: "net", desc: false }])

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

	const dedupedData = useMemo(() => data && foldSnmpDuplicates(data), [data])

	// categories switched off with the display sliders; the devices are still polled
	const [hidden, setHidden] = useBrowserStorage<string[]>("snmp-hidden-categories", [])
	const [locations, setLocations] = useState(NO_LOCATION_FILTER)
	const shownData = useMemo(
		() => dedupedData?.filter((n) => !hidden.includes(categoryOf(n)) && matchesLocation(n.location, locations)),
		[dedupedData, hidden, locations]
	)
	const changeLocations = (f: LocationFilter) => {
		setLocations(f)
		resetPageIndex()
	}

	const table = useReactTable({
		data: shownData ?? [],
		columns,
		getCoreRowModel: getCoreRowModel(),
		getSortedRowModel: getSortedRowModel(),
		getFilteredRowModel: getFilteredRowModel(),
		getPaginationRowModel: getPaginationRowModel(),
		autoResetPageIndex: false,
		onPaginationChange,
		onSortingChange: (updater) => {
			setSorting(updater)
			resetPageIndex()
		},
		onColumnVisibilityChange: tableSettings.onColumnVisibilityChange,
		defaultColumn: { sortUndefined: "last", size: 100, minSize: 0 },
		state: {
			sorting,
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
				n._altHosts?.join(" "),
				n.serial,
				n.base_mac,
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

	/** all pages of the table, as it is narrowed down and sorted now */
	async function downloadPdf() {
		setMakingPdf(true)
		try {
			const { generateSnmpReport } = await import("@/lib/snmp-report")
			const present = new Set(dedupedData?.map(categoryOf))
			const off = hidden.filter((c) => present.has(c)).map((c) => deviceTypeLabels[c]?.() ?? "Other")
			const places = [...locations.building, ...locations.area, ...locations.placement]
			generateSnmpReport(
				table.getSortedRowModel().rows.map((r) => r.original),
				{
					columns: visibleColumns.map((c) => c.id),
					filters: [globalFilter && `with "${globalFilter}"`, places.length > 0 && `in ${places.map((p) => p || "no location").join(", ")}`, off.length > 0 && `without ${off.join(", ")}`].filter(
						(x): x is string => !!x
					),
					total: dedupedData?.length ?? 0,
					agent: system?.name,
				}
			)
		} catch (e) {
			toast({ title: t`The PDF could not be created`, description: (e as Error)?.message, variant: "destructive" })
		} finally {
			setMakingPdf(false)
		}
	}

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
								<FeatureSwitch name="snmp" what={<Trans>Polling</Trans>} />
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
							<FeatureSwitch name="snmp" what={<Trans>Polling</Trans>} />
						</CardTitle>
						<CardDescription className="flex">
							<Trans>Click on a node to view its readings, interfaces and energy.</Trans>
						</CardDescription>
					</div>
					<div className="flex flex-wrap gap-2 ms-auto w-full md:w-auto">
						{actions}
						<TableFilterInput value={globalFilter} onChange={table.setGlobalFilter}>
							<LocationFilterMenu nodes={dedupedData ?? []} filter={locations} setFilter={changeLocations} />
						</TableFilterInput>
						<Button
							variant="outline"
							size="icon"
							className="size-9 shrink-0"
							disabled={makingPdf || !table.getFilteredRowModel().rows.length}
							onClick={downloadPdf}
							title={t`Download these devices as a PDF`}
							aria-label={t`Download these devices as a PDF`}
						>
							{makingPdf ? <LoaderCircleIcon className="size-4 animate-spin" /> : <FileDownIcon className="size-4" />}
						</Button>
						<TableSettingsMenu table={table} />
					</div>
				</div>
			</CardHeader>
			{dedupedData && (
				<CategorySliders
					nodes={dedupedData}
					hidden={hidden}
					setHidden={(h) => {
						setHidden(h)
						resetPageIndex()
					}}
				/>
			)}
			<LocationChips nodes={dedupedData ?? []} filter={locations} setFilter={changeLocations} />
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
