import { t } from "@lingui/core/macro"
import { Trans, useLingui } from "@lingui/react/macro"
import { Building2Icon, CheckIcon, ChevronDownIcon, FileTextIcon, LoaderCircleIcon, MapPinOffIcon, MoveIcon, PencilIcon, PlusIcon, SearchIcon, Trash2Icon } from "lucide-react"
import { createContext, memo, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react"
import { FooterRepoLink } from "@/components/footer-repo-link"
import { DOT, DeviceDetails, TEXT } from "@/components/home/device-status"
import { VendorIcon, useVendorIcons } from "@/components/nodes/vendor-icon"
import { DeviceTypeIcon } from "@/components/snmp-table/device-type"
import { SnmpNodeSheet } from "@/components/snmp-table/node-sheet"
import { Button } from "@/components/ui/button"
import { Card } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { useToast } from "@/components/ui/use-toast"
import { isReadOnlyUser, pb } from "@/lib/api"
import { type Building, type PlaceRecord, arrange, cleanName, isWithin, locationOf, planRename, validName } from "@/lib/buildings"
import { type DeviceStatus, type Rag, type StatusCategory, order, statusCategories, worst } from "@/lib/device-status"
import { deviceTypeLabels, snmpDeviceType } from "@/lib/snmp"
import type { LocationLevel, SnmpLocation } from "@/lib/snmp-location"
import { cn } from "@/lib/utils"
import type { SnmpNodeRecord } from "@/types"

/**
 * The buildings as a diagram (fork addition): areas inside them, placements inside those, and
 * the devices in each with their category, maker and status. It is drawn from the devices'
 * locations; places can also be made here, and devices put in them.
 */

type Device = StatusCategory["devices"][number] & { category: string }

interface Page {
	arranging: boolean
	selected: Set<string>
	shown: (d: Device) => boolean
	icons: Record<string, string>
	click: (d: Device) => void
	drag: (d: Device) => void
	/** the selected devices go here; "" gives them back the location they report */
	put: (location: string) => void
	add: (level: LocationLevel, place: SnmpLocation) => void
	rename: (level: LocationLevel, place: SnmpLocation, name: string) => void
	remove: (level: LocationLevel, place: SnmpLocation) => void
}
const PageContext = createContext<Page | null>(null)
const usePage = () => useContext(PageContext) as Page

const notDefined = () => t`Not defined`

/** accepts devices dragged onto it */
function useDrop(location: string | null) {
	const { arranging, put } = usePage()
	const [over, setOver] = useState(false)
	if (!arranging || location === null) return { over: false, drop: {} }
	return {
		over,
		drop: {
			onDragOver: (e: React.DragEvent) => {
				e.preventDefault()
				e.dataTransfer.dropEffect = "move"
				setOver(true)
			},
			onDragLeave: (e: React.DragEvent) => {
				if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOver(false)
			},
			onDrop: (e: React.DragEvent) => {
				e.preventDefault()
				e.stopPropagation()
				setOver(false)
				put(location)
			},
		},
	}
}

/** a name to type in place; Enter keeps it, Escape or an empty one doesn't */
function NameInput({ level, value = "", done }: { level: LocationLevel; value?: string; done: (name: string | null) => void }) {
	const [text, setText] = useState(value)
	const ended = useRef(false)
	const end = (keep: boolean) => {
		if (ended.current) return
		ended.current = true
		const name = cleanName(level, text)
		done(keep && validName(level, name) && name !== value ? name : null)
	}
	return (
		<Input
			autoFocus
			value={text}
			maxLength={80}
			className="h-7 w-40 px-2 text-sm font-normal"
			aria-label={t`Name`}
			placeholder={t`Name`}
			onChange={(e) => setText(e.target.value)}
			onKeyDown={(e) => {
				if (e.key === "Enter") end(true)
				if (e.key === "Escape") end(false)
			}}
			onBlur={() => end(true)}
		/>
	)
}

function AddPlace({ level, within, label }: { level: LocationLevel; within: SnmpLocation; label: string }) {
	const { arranging, add } = usePage()
	const [open, setOpen] = useState(false)
	if (!arranging) return null
	if (open)
		return (
			<NameInput
				level={level}
				done={(name) => {
					setOpen(false)
					if (name) add(level, { ...within, [level]: name })
				}}
			/>
		)
	return (
		<button
			type="button"
			className="inline-flex h-7 items-center gap-1 rounded-md border border-dashed px-2 text-xs text-muted-foreground hover:border-foreground/40 hover:text-foreground"
			onClick={() => setOpen(true)}
		>
			<PlusIcon className="size-3.5" />
			{label}
		</button>
	)
}

/** the name of a place, to rename or remove while arranging */
function PlaceName({ level, place, empty }: { level: LocationLevel; place: SnmpLocation; empty: boolean }) {
	const { arranging, rename, remove } = usePage()
	const [editing, setEditing] = useState(false)
	const name = place[level]
	if (editing)
		return (
			<NameInput
				level={level}
				value={name}
				done={(to) => {
					setEditing(false)
					if (to) rename(level, place, to)
				}}
			/>
		)
	return (
		<span className="inline-flex min-w-0 items-center gap-1">
			<span className={cn("truncate", !name && "font-normal text-muted-foreground")} title={name || notDefined()}>
				{name || notDefined()}
			</span>
			{arranging && (
				<button
					type="button"
					className="shrink-0 rounded p-1 text-muted-foreground hover:text-foreground"
					aria-label={t`Rename ${name || notDefined()}`}
					onClick={() => setEditing(true)}
				>
					<PencilIcon className="size-3" />
				</button>
			)}
			{arranging && empty && (
				<button
					type="button"
					className="shrink-0 rounded p-1 text-muted-foreground hover:text-red-500"
					aria-label={t`Remove ${name}`}
					onClick={() => remove(level, place)}
				>
					<Trash2Icon className="size-3" />
				</button>
			)}
		</span>
	)
}

/** how many devices are red, amber and green */
function RagCounts({ devices }: { devices: Device[] }) {
	return (
		<span className="inline-flex shrink-0 items-center gap-2 text-xs font-medium tabular-nums">
			{order.map((rag) => {
				const n = devices.filter((d) => d.rag === rag).length
				return n > 0 ? (
					<span key={rag} className={cn("inline-flex items-center gap-1", TEXT[rag])}>
						<span className={cn("size-2 rounded-[2px]", DOT[rag])} />
						{n}
					</span>
				) : null
			})}
		</span>
	)
}

/** a device, as a unit in a rack */
function DeviceUnit({ d }: { d: Device }) {
	const { arranging, selected, shown, icons, click, drag } = usePage()
	const picked = arranging && selected.has(d.id)
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<button
					type="button"
					draggable={arranging}
					onDragStart={(e) => {
						e.dataTransfer.effectAllowed = "move"
						e.dataTransfer.setData("text/plain", d.name)
						drag(d)
					}}
					onClick={() => click(d)}
					aria-pressed={arranging ? picked : undefined}
					className={cn(
						"flex h-7 w-full min-w-0 items-center gap-1.5 rounded-[4px] border bg-card px-1.5 text-start text-xs transition-[opacity,border-color]",
						"hover:border-foreground/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
						arranging && "cursor-grab active:cursor-grabbing",
						picked && "border-sky-500 bg-sky-500/15 hover:border-sky-500",
						!shown(d) && "opacity-20"
					)}
				>
					{picked ? (
						<CheckIcon className="size-2.5 shrink-0 text-sky-500" strokeWidth={4} />
					) : (
						<span className={cn("size-2.5 shrink-0 rounded-[2.5px]", DOT[d.rag], d.rag === "red" && "motion-safe:animate-pulse")} />
					)}
					<span className="pointer-events-none inline-flex shrink-0">
						<DeviceTypeIcon type={d.category} className="size-3.5" />
					</span>
					{d.vendor && (
						<span className="pointer-events-none inline-flex shrink-0">
							<VendorIcon vendor={d.vendor} code={d.icon} icons={icons} />
						</span>
					)}
					<span className="truncate">{d.name}</span>
				</button>
			</TooltipTrigger>
			<TooltipContent>
				<DeviceDetails d={d} />
				<div className="text-xs text-muted-foreground">
					{[deviceTypeLabels[d.category]?.() ?? t`Other`, d.vendor, d.model].filter(Boolean).join(" · ")}
				</div>
				<div className="text-xs text-muted-foreground">
					{t`Location`}: {d.location || notDefined()}
					{d.placed && ` (${t`placed by hand`})`}
				</div>
			</TooltipContent>
		</Tooltip>
	)
}

const EDGE: Record<Rag, string> = {
	red: "border-red-500/70",
	amber: "border-amber-500/60",
	green: "border-border",
	none: "border-border",
}

/** a placement drawn as a rack: a nameplate, rails with holes, and a device per unit */
function Rack({ place, devices }: { place: SnmpLocation; devices: Device[] }) {
	const { arranging, selected, put } = usePage()
	const location = locationOf(place.building, place.area, place.placement)
	// an area and a placement without a name are no place
	const { over, drop } = useDrop(place.area || place.placement ? location : null)
	return (
		<div
			{...drop}
			className={cn(
				"w-72 max-w-full overflow-hidden rounded-md border-2 bg-muted/40 shadow-sm",
				EDGE[worst(devices.map((d) => d.rag))],
				!place.placement && "border-dashed",
				over && "border-sky-500 bg-sky-500/10"
			)}
		>
			<div className="flex h-8 items-center justify-between gap-2 border-b bg-muted/70 px-2.5 text-xs font-semibold">
				<PlaceName level="placement" place={place} empty={devices.length === 0} />
				<RagCounts devices={devices} />
			</div>
			<div className="rack-rails grid gap-1 px-4 py-1.5">
				{devices.map((d) => (
					<DeviceUnit key={d.id} d={d} />
				))}
				{/* this row is there all the time while arranging, or racks would move as a drag starts */}
				{(arranging ? selected.size === 0 : devices.length === 0) && (
					<div className="flex h-7 items-center justify-center rounded-[4px] border border-dashed text-xs text-muted-foreground">
						{arranging ? <Trans>Drop devices here</Trans> : <Trans>Empty</Trans>}
					</div>
				)}
				{arranging && selected.size > 0 && (
					<button
						type="button"
						className="h-7 rounded-[4px] border border-dashed border-sky-500/70 text-xs text-sky-600 hover:bg-sky-500/10 dark:text-sky-400"
						onClick={() => put(location)}
					>
						<Trans>Put {selected.size} here</Trans>
					</button>
				)}
			</div>
		</div>
	)
}

function BuildingCard({ building }: { building: Building<Device> }) {
	const { arranging } = usePage()
	const [open, setOpen] = useState(true)
	const devices = building.areas.flatMap((a) => a.placements.flatMap((p) => p.devices))
	const at = { building: building.name, area: "", placement: "" }
	return (
		<section className="mb-5">
			{/* the roof */}
			<div className="mx-auto h-2 w-[calc(100%-2.5rem)] rounded-t-md border border-b-0 bg-muted" aria-hidden />
			<Card className="overflow-hidden rounded-lg">
				<div className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b bg-muted/50 px-3 py-2.5 sm:px-4">
					<button
						type="button"
						className="flex items-center gap-2 text-muted-foreground hover:text-foreground"
						aria-expanded={open}
						aria-label={open ? t`Close ${building.name}` : t`Open ${building.name}`}
						onClick={() => setOpen(!open)}
					>
						<ChevronDownIcon className={cn("size-4 transition-transform", !open && "-rotate-90 rtl:rotate-90")} />
						<Building2Icon className="size-5" strokeWidth={1.5} />
					</button>
					<h2 className="min-w-0 text-lg font-semibold">
						<PlaceName level="building" place={at} empty={devices.length === 0} />
					</h2>
					<RagCounts devices={devices} />
					<div className="ms-auto">
						<AddPlace level="area" within={at} label={t`Area`} />
					</div>
				</div>
				{open && (
					<div className="flex flex-wrap items-stretch gap-3 p-3 sm:p-4">
						{building.areas.map((a) => {
							const inside = a.placements.flatMap((p) => p.devices)
							const here = { ...at, area: a.name }
							return (
								<div key={a.name.toLowerCase()} className="max-w-full grow rounded-md border bg-background/60 p-3">
									<div className="mb-2.5 flex min-h-7 flex-wrap items-center gap-x-3 gap-y-1 text-sm font-semibold">
										<PlaceName level="area" place={here} empty={inside.length === 0} />
										<RagCounts devices={inside} />
										{a.name && (
											<div className="ms-auto">
												<AddPlace level="placement" within={here} label={t`Placement`} />
											</div>
										)}
									</div>
									<div className="flex flex-wrap items-start gap-3">
										{a.placements.map((p) => (
											<Rack key={p.name.toLowerCase()} place={{ ...here, placement: p.name }} devices={p.devices} />
										))}
										{a.placements.length === 0 && (
											<p className="text-xs text-muted-foreground">
												{arranging ? <Trans>Add a placement, such as a rack</Trans> : <Trans>No placements yet</Trans>}
											</p>
										)}
									</div>
								</div>
							)
						})}
						{building.areas.length === 0 && (
							<p className="text-sm text-muted-foreground">
								{arranging ? <Trans>Add an area, such as a hall or a room</Trans> : <Trans>No areas yet</Trans>}
							</p>
						)}
					</div>
				)}
			</Card>
		</section>
	)
}

/** devices without a usable location, by category */
function Unplaced({ devices }: { devices: Device[] }) {
	const { over, drop } = useDrop("")
	const { shown, arranging } = usePage()
	const list = devices.filter(shown)
	if (devices.length === 0) return null
	return (
		<Card {...drop} className={cn("mb-5 rounded-lg border-dashed", over && "border-sky-500 bg-sky-500/10")}>
			<div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 pt-3 sm:px-4">
				<MapPinOffIcon className="size-4 text-muted-foreground" />
				<h2 className="font-semibold">{notDefined()}</h2>
				<RagCounts devices={devices} />
				<p className="text-xs text-muted-foreground">
					{arranging ? (
						<Trans>Drag these to a placement, or click some and choose where to put them</Trans>
					) : (
						<Trans>The SNMP location of these isn't in the form Building.Area.Placement</Trans>
					)}
				</p>
			</div>
			<div className="grid grid-cols-[repeat(auto-fill,minmax(16rem,1fr))] gap-1.5 p-3 sm:p-4">
				{list.map((d) => (
					<DeviceUnit key={d.id} d={d} />
				))}
			</div>
		</Card>
	)
}

function PdfButton({ buildings, unplaced }: { buildings: Building<Device>[]; unplaced: Device[] }) {
	const { toast } = useToast()
	const { icons } = usePage()
	const [busy, setBusy] = useState(false)
	return (
		<Button
			variant="outline"
			className="gap-2"
			disabled={busy}
			title={t`Download the diagram and a list of the devices as a PDF`}
			onClick={async () => {
				setBusy(true)
				try {
					const { generateBuildingsPdf } = await import("@/lib/buildings-pdf")
					await generateBuildingsPdf(buildings, unplaced, icons)
				} catch (e) {
					toast({ title: t`The PDF could not be created`, description: (e as Error)?.message, variant: "destructive" })
				}
				setBusy(false)
			}}
		>
			{busy ? <LoaderCircleIcon className="size-4 animate-spin" /> : <FileTextIcon className="size-4" />}
			PDF
		</Button>
	)
}

export default memo(() => {
	const { t } = useLingui()
	const { toast } = useToast()
	const icons = useVendorIcons()
	const [status, setStatus] = useState<DeviceStatus[] | null>(null)
	const [places, setPlaces] = useState<PlaceRecord[]>([])
	const [arranging, setArranging] = useState(false)
	const [selected, setSelected] = useState<Set<string>>(new Set())
	const [busy, setBusy] = useState(false)
	const [query, setQuery] = useState("")
	const [sheetOpen, setSheetOpen] = useState(false)
	const activeNode = useRef<SnmpNodeRecord | null>(null)

	useEffect(() => {
		document.title = `${t`Buildings`} / Songololo`
	}, [t])

	const load = useCallback(
		() =>
			Promise.all([
				pb.send<DeviceStatus[]>("/api/beszel/device-status", { requestKey: "buildings-status" }).then(setStatus),
				pb.collection<PlaceRecord>("places").getFullList({ requestKey: "buildings-places" }).then(setPlaces),
			]).catch(() => {}),
		[]
	)
	useEffect(() => {
		load()
		const i = setInterval(load, 30_000)
		return () => clearInterval(i)
	}, [load])

	const devices = useMemo(
		() =>
			statusCategories(status ?? [], Object.keys(deviceTypeLabels), snmpDeviceType).flatMap((c) =>
				c.devices.map((d): Device => ({ ...d, category: c.type }))
			),
		[status]
	)
	const { buildings, unplaced } = useMemo(() => arrange(devices, places), [devices, places])

	/** does the work, then shows how things are, also when it failed halfway */
	async function change(work: () => Promise<unknown>) {
		if (busy) return
		setBusy(true)
		try {
			await work()
		} catch (e) {
			toast({ title: t`Not everything could be changed`, description: (e as Error)?.message, variant: "destructive" })
		}
		await load()
		setBusy(false)
	}

	/** a device polled at several addresses is several records, which stay together */
	async function setLocation(d: Device, location: string) {
		const ids = (status ?? [])
			.filter((s) => s.system === d.system && s.device && (s.id === d.id || d.alts.includes(s.host)))
			.map((s) => s.device as string)
		for (const id of ids) await pb.collection("snmp_devices").update(id, { location }, { requestKey: null })
	}

	const words = query.toLowerCase().split(/\s+/).filter(Boolean)
	const page: Page = {
		arranging,
		selected,
		icons,
		shown: (d) => {
			if (!words.length) return true
			const text = [d.name, d.host, ...d.alts, d.vendor, d.model, d.location, deviceTypeLabels[d.category]?.()].join(" ").toLowerCase()
			return words.every((w) => text.includes(w))
		},
		click: async (d) => {
			if (arranging) {
				const next = new Set(selected)
				if (!next.delete(d.id)) next.add(d.id)
				setSelected(next)
				return
			}
			try {
				activeNode.current = await pb.collection<SnmpNodeRecord>("snmp_nodes").getOne(d.id, { requestKey: "buildings-node" })
				setSheetOpen(true)
			} catch (e) {
				if (!(e as { isAbort?: boolean })?.isAbort) toast({ title: t`Couldn't open the device`, variant: "destructive" })
			}
		},
		drag: (d) => {
			if (!selected.has(d.id)) setSelected(new Set([d.id]))
		},
		put: (location) => {
			const moved = devices.filter((d) => selected.has(d.id) && (location ? d.location !== location : d.placed))
			setSelected(new Set())
			if (moved.length)
				change(async () => {
					for (const d of moved) await setLocation(d, location)
				})
		},
		add: (_level, place) => {
			const { building, area, placement } = place
			change(() => pb.collection("places").create({ building, area, placement }, { requestKey: null }))
		},
		rename: (level, place, name) =>
			change(async () => {
				const plan = planRename(devices, places, place, level, name)
				for (const { id, building, area, placement } of plan.update)
					await pb.collection("places").update(id, { building, area, placement }, { requestKey: null })
				for (const p of plan.remove) await pb.collection("places").delete(p.id, { requestKey: null })
				for (const m of plan.move) await setLocation(m.device, m.location)
			}),
		remove: (level, place) =>
			change(async () => {
				for (const p of places.filter((x) => isWithin(x, place, level))) await pb.collection("places").delete(p.id, { requestKey: null })
			}),
	}

	const byHand = devices.some((d) => selected.has(d.id) && d.placed)
	const found = devices.filter(page.shown)

	return (
		<PageContext.Provider value={page}>
			<Card className="mb-5 flex flex-wrap items-center gap-x-4 gap-y-3 px-4 py-4 sm:px-6">
				<div className="me-auto">
					<h1 className="text-2xl font-semibold">
						<Trans>Buildings</Trans>
					</h1>
					<p className="mt-1 text-sm text-muted-foreground">
						{arranging && selected.size > 0 ? (
							<span className="inline-flex flex-wrap items-center gap-x-3">
								<span className="text-foreground">
									<Trans>{selected.size} selected</Trans>
								</span>
								{byHand && (
									<button type="button" className="underline underline-offset-2 hover:text-foreground" onClick={() => page.put("")}>
										<Trans>Use the location they report</Trans>
									</button>
								)}
								<button type="button" className="underline underline-offset-2 hover:text-foreground" onClick={() => setSelected(new Set())}>
									<Trans>Clear</Trans>
								</button>
							</span>
						) : (
							<Trans>Where the SNMP devices are, from their location or placed by hand.</Trans>
						)}
					</p>
				</div>
				<div className="relative">
					<SearchIcon className="absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
					<Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t`Find a device...`} className="w-56 ps-9" />
				</div>
				{arranging && words.length > 0 && found.length > 0 && (
					<Button variant="outline" onClick={() => setSelected(new Set(found.map((d) => d.id)))}>
						<Trans>Select {found.length}</Trans>
					</Button>
				)}
				{arranging && <AddPlace level="building" within={{ building: "", area: "", placement: "" }} label={t`Building`} />}
				{!arranging && devices.length + buildings.length > 0 && <PdfButton buildings={buildings} unplaced={unplaced} />}
				{!isReadOnlyUser() && (
					<Button
						variant={arranging ? "default" : "outline"}
						className="gap-2"
						disabled={busy}
						onClick={() => {
							setArranging(!arranging)
							setSelected(new Set())
						}}
					>
						{arranging ? <CheckIcon className="size-4" /> : <MoveIcon className="size-4" />}
						{arranging ? <Trans>Done</Trans> : <Trans>Arrange</Trans>}
					</Button>
				)}
			</Card>
			<div className={cn("transition-opacity", busy && "pointer-events-none opacity-60")} aria-busy={busy}>
				{status && buildings.length === 0 && (
					<Card className="mb-5 grid place-items-center gap-2 px-6 py-10 text-center text-sm text-muted-foreground">
						<Building2Icon className="size-8" strokeWidth={1.25} />
						<Trans>No buildings yet. Choose Arrange to add one, or set the SNMP location of a device to Building.Area.Placement.</Trans>
					</Card>
				)}
				{buildings.map((b) => (
					<BuildingCard key={b.name.toLowerCase()} building={b} />
				))}
				<Unplaced devices={unplaced} />
			</div>
			<SnmpNodeSheet sheetOpen={sheetOpen} setSheetOpen={setSheetOpen} activeNode={activeNode} onChanged={load} />
			<FooterRepoLink />
		</PageContext.Provider>
	)
})
