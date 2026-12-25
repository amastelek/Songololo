import { t } from "@lingui/core/macro"
import { Trans, useLingui } from "@lingui/react/macro"
import { Building2Icon, CableIcon, CheckIcon, ChevronDownIcon, FileTextIcon, LoaderCircleIcon, MapPinOffIcon, MoveIcon, PencilIcon, PlusIcon, SearchIcon, Trash2Icon } from "lucide-react"
import { createContext, memo, useCallback, useContext, useEffect, useMemo, useRef, useState } from "react"
import { $wiredDevice, BuildingWires } from "@/components/building-wires"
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
import { type Wire, type WireKind, toAccessPoint, wireKind, wiresOf } from "@/lib/wires"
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
	/** connections, or null when they aren't shown */
	wires: Wire[] | null
	/** a device by its snmp_devices id */
	device: (id: string) => Device | undefined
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

const HOW = { lldp: "LLDP", cdp: "CDP", mac: "MAC" }

/** what a device is connected to, port by port */
function Connections({ d }: { d: Device }) {
	const { wires, device } = usePage()
	if (!wires) return null
	const list = wiresOf(d.device ?? "", wires).sort((a, b) => (a.port ?? "").localeCompare(b.port ?? "", undefined, { numeric: true }))
	const max = 12
	return (
		<div className="mt-1.5 border-t pt-1.5 text-xs">
			{list.length === 0 && <span className="text-muted-foreground">{t`No connection found`}</span>}
			{list.slice(0, max).map((w, i) => (
				<div key={i}>
					{w.port && <span className="text-muted-foreground">{w.port} </span>}→ {device(w.to)?.name}
					{w.toPort && <span className="text-muted-foreground"> {w.toPort}</span>}
					<span className="text-muted-foreground"> ({[HOW[w.how], w.near && t`maybe through another device`].filter(Boolean).join(", ")})</span>
				</div>
			))}
			{list.length > max && <div className="text-muted-foreground">{t`and ${list.length - max} more`}</div>}
		</div>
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
					data-device={d.device}
					onPointerEnter={() => $wiredDevice.set(d.device ?? "")}
					onPointerLeave={() => $wiredDevice.set("")}
					onFocus={() => $wiredDevice.set(d.device ?? "")}
					onBlur={() => $wiredDevice.set("")}
					draggable={arranging}
					onDragStart={(e) => {
						e.dataTransfer.effectAllowed = "move"
						e.dataTransfer.setData("text/plain", d.name)
						drag(d)
					}}
					onClick={() => click(d)}
					aria-pressed={arranging ? picked : undefined}
					className={cn(
						"relative z-[2] flex h-7 w-full min-w-0 items-center gap-1.5 rounded-[4px] border bg-card px-1.5 text-start text-xs transition-[opacity,border-color]",
						"hover:border-foreground/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
						arranging && "cursor-grab active:cursor-grabbing",
						picked && "border-sky-500 bg-sky-500/15 hover:border-sky-500",
						!shown(d) && "[&>*]:opacity-20"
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
			<TooltipContent aria-label={[d.name, d.host, d.reasons?.join(". ") || t`Up`].join(", ")}>
				<DeviceDetails d={d} />
				<div className="text-xs text-muted-foreground">
					{[deviceTypeLabels[d.category]?.() ?? t`Other`, d.vendor, d.model].filter(Boolean).join(" · ")}
				</div>
				<div className="text-xs text-muted-foreground">
					{t`Location`}: {d.location || notDefined()}
					{d.placed && ` (${t`placed by hand`})`}
				</div>
				<Connections d={d} />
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
				"relative z-[2] w-72 max-w-full overflow-hidden rounded-md border-2 bg-card shadow-sm",
				EDGE[worst(devices.map((d) => d.rag))],
				!place.placement && "border-dashed",
				over && "border-sky-500 bg-sky-500/10"
			)}
		>
			<div className="flex h-8 items-center justify-between gap-2 border-b bg-muted px-2.5 text-xs font-semibold">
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
					{/* closed, the wires of its devices end at the name */}
					<h2 data-holds={open ? undefined : devices.map((d) => d.device).join(" ")} className="min-w-0 text-lg font-semibold">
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

const WIRES_KEY = "songololo-building-wires"
function readWired() {
	try {
		return localStorage.getItem(WIRES_KEY) !== "off"
	} catch {
		return true
	}
}
function writeWired(on: boolean) {
	try {
		localStorage.setItem(WIRES_KEY, on ? "on" : "off")
	} catch {}
}

function Legend({ color, n, label }: { color: string; n: number; label: string }) {
	if (n === 0) return null
	return (
		<span className="inline-flex items-center gap-1.5">
			<span className={cn("h-0.5 w-4 rounded", color)} />
			{n} {label}
		</span>
	)
}

function PdfButton({ buildings, unplaced, wires }: { buildings: Building<Device>[]; unplaced: Device[]; wires: Wire[] }) {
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
					await generateBuildingsPdf(buildings, unplaced, icons, wires)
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
	const [found, setFound] = useState<Wire[]>([])
	const [wired, setWired] = useState(readWired)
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
				pb.send<Wire[]>("/api/beszel/wires", { requestKey: "buildings-wires" }).then(setFound),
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
	const byDevice = useMemo(() => new Map(devices.map((d) => [d.device ?? "", d])), [devices])
	// a device polled at several addresses is drawn once
	const wires = useMemo(() => {
		const drawn = new Map<string, string>()
		const at = new Map((status ?? []).map((s) => [`${s.system}|${s.host}`, s.device ?? ""]))
		for (const d of devices) for (const host of [d.host, ...d.alts]) drawn.set(at.get(`${d.system}|${host}`) ?? "", d.device ?? "")
		return found
			.map((w) => ({ ...w, a: drawn.get(w.a) ?? "", b: drawn.get(w.b) ?? "" }))
			.filter((w) => w.a && w.b && w.a !== w.b)
	}, [found, devices, status])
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
		wires: wired ? wires : null,
		device: (id) => byDevice.get(id),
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
	const matching = devices.filter(page.shown)
	const loose = new Set(unplaced.map((d) => d.device))
	const end = (id: string) => {
		const d = byDevice.get(id)
		return d && { category: d.category, placed: !loose.has(id) }
	}
	const kinds = wires.map((w) => wireKind(w, end(w.a), end(w.b)))
	const count = (kind: WireKind) => kinds.filter((k) => k === kind).length
	const unwired = devices.length - new Set(wires.flatMap((w) => [w.a, w.b])).size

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
							<>
								<Trans>Where the SNMP devices are, from their location or placed by hand.</Trans>
								{wired && !arranging && status && (
									<span className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs">
										<Legend color="bg-emerald-600 dark:bg-emerald-400" n={count("switches")} label={t`switch to switch`} />
										<Legend color="bg-sky-600 dark:bg-sky-400" n={count("told")} label="LLDP / CDP" />
										<Legend color="bg-amber-500 dark:bg-amber-400" n={count("mac")} label={t`MAC tables`} />
										<Legend color="bg-violet-600 dark:bg-violet-400" n={count("loose")} label={t`to devices not defined`} />
										{wires.some((w) => toAccessPoint(end(w.a), end(w.b))) && <span>{t`Dotted: access point`}</span>}
										{wires.some((w) => w.near) && <span>{t`Dashed: maybe through another device`}</span>}
										{unwired > 0 && <span>{t`${unwired} without a connection`}</span>}
									</span>
								)}
							</>
						)}
					</p>
				</div>
				<div className="relative">
					<SearchIcon className="absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
					<Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t`Find a device...`} className="w-56 ps-9" />
				</div>
				{arranging && words.length > 0 && matching.length > 0 && (
					<Button variant="outline" onClick={() => setSelected(new Set(matching.map((d) => d.id)))}>
						<Trans>Select {matching.length}</Trans>
					</Button>
				)}
				{arranging && <AddPlace level="building" within={{ building: "", area: "", placement: "" }} label={t`Building`} />}
				{!arranging && (
					<Button
						variant="outline"
						className={cn("gap-2", wired && "text-sky-600 dark:text-sky-400")}
						aria-pressed={wired}
						title={t`Show how the devices are connected`}
						onClick={() => {
							setWired(!wired)
							writeWired(!wired)
						}}
					>
						<CableIcon className="size-4" />
						<Trans>Wires</Trans>
					</Button>
				)}
				{!arranging && devices.length + buildings.length > 0 && <PdfButton buildings={buildings} unplaced={unplaced} wires={wires} />}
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
			<div className={cn("relative isolate transition-opacity", busy && "pointer-events-none opacity-60")} aria-busy={busy}>
				{wired && !arranging && (
					<BuildingWires
						wires={wires}
						end={end}
						shown={(id) => {
							const d = byDevice.get(id)
							return !!d && page.shown(d)
						}}
					/>
				)}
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
