import { type LocationLevel, type SnmpLocation, parseLocation } from "@/lib/snmp-location"

/** the Buildings page (fork addition): buildings hold areas, areas hold placements, those devices */

/** a place made by hand; an area without a placement has "" for it, and so on */
export interface PlaceRecord extends SnmpLocation {
	id: string
}

export interface Placement<T> {
	name: string
	devices: T[]
}
export interface Area<T> {
	name: string
	placements: Placement<T>[]
}
export interface Building<T> {
	name: string
	areas: Area<T>[]
}

const low = (s: string) => s.toLowerCase()
export const samePlace = (a: string, b: string) => low(a) === low(b)

/** by name, numbers by value, not defined last */
const byName = (a: { name: string }, b: { name: string }) =>
	Number(!a.name) - Number(!b.name) || a.name.localeCompare(b.name, undefined, { numeric: true })

/** the one of that name, made when it isn't there */
function child<C extends { name: string }>(list: C[], name: string, make: () => C): C {
	let c = list.find((x) => samePlace(x.name, name))
	if (!c) {
		c = make()
		list.push(c)
	}
	return c
}

/** everything in its place: from the devices' locations and the places made by hand */
export function arrange<T extends { location?: string }>(devices: T[], places: SnmpLocation[]) {
	const buildings: Building<T>[] = []
	const unplaced: T[] = []
	const building = (name: string) => child(buildings, name, () => ({ name, areas: [] }))
	const area = (b: string, name: string) => child(building(b).areas, name, () => ({ name, placements: [] }))
	const placement = (b: string, a: string, name: string) => child(area(b, a).placements, name, () => ({ name, devices: [] }))
	for (const p of places) {
		if (p.placement) placement(p.building, p.area, p.placement)
		else if (p.area) area(p.building, p.area)
		else building(p.building)
	}
	for (const d of devices) {
		const l = parseLocation(d.location)
		if (l) placement(l.building, l.area, l.placement).devices.push(d)
		else unplaced.push(d)
	}
	buildings.sort(byName)
	for (const b of buildings) {
		b.areas.sort(byName)
		for (const a of b.areas) a.placements.sort(byName)
	}
	return { buildings, unplaced }
}

export const locationOf = (building: string, area: string, placement: string) =>
	placement ? `${building}.${area}.${placement}` : `${building}.${area}`

/** a name as it can be kept: a dot ends a building or an area */
export function cleanName(level: LocationLevel, raw: string): string {
	const name = raw.trim().replace(/\s+/g, " ")
	return (level === "placement" ? name.replace(/^\.+|\.+$/g, "") : name.replace(/\./g, "-")).slice(0, 80)
}
/** a building needs a letter, or it would read as a number or an address */
export const validName = (level: LocationLevel, name: string) => !!name && (level !== "building" || /\p{L}/u.test(name))

const LEVELS: LocationLevel[] = ["building", "area", "placement"]

/** whether a location is in the place, or is it; the place's level says how far to look */
export function isWithin(at: SnmpLocation, place: SnmpLocation, level: LocationLevel) {
	return LEVELS.slice(0, LEVELS.indexOf(level) + 1).every((l) => samePlace(at[l], place[l]))
}

/** what changes when a place gets another name */
export function planRename<T extends { location?: string }>(
	devices: T[],
	places: PlaceRecord[],
	place: SnmpLocation,
	level: LocationLevel,
	name: string
) {
	const move: { device: T; location: string }[] = []
	for (const device of devices) {
		const l = parseLocation(device.location)
		if (!l || !isWithin(l, place, level)) continue
		const to = { ...l, [level]: name }
		move.push({ device, location: locationOf(to.building, to.area, to.placement) })
	}
	const update: PlaceRecord[] = []
	const remove: PlaceRecord[] = []
	for (const p of places.filter((x) => isWithin(x, place, level))) {
		const to = { ...p, [level]: name }
		// joined with a place that has that name already
		const taken = places.some((o) => o.id !== p.id && LEVELS.every((l) => samePlace(o[l], to[l])))
		;(taken ? remove : update).push(taken ? p : to)
	}
	return { move, update, remove }
}

/** a rack on paper: a long one is cut into pieces that fit on a page */
export interface RackPiece<T> {
	name: string
	devices: T[]
	/** 0 for the first piece */
	part: number
}
export interface AreaBlock<T> {
	name: string
	racks: RackPiece<T>[]
	/** racks side by side */
	columns: number
}

/**
 * Sets out the areas of a building for paper: small ones share a line when their widths fit,
 * one with more racks than fit side by side has a line of its own.
 */
export function layOut<T>(areas: Area<T>[], columns: number, units: number, width: (columns: number) => number, total: number, gap: number) {
	const lines: AreaBlock<T>[][] = []
	let used = 0
	for (const a of areas) {
		const racks = a.placements.flatMap((p) => {
			const pieces: RackPiece<T>[] = []
			for (let i = 0; i === 0 || i < p.devices.length; i += units)
				pieces.push({ name: p.name, devices: p.devices.slice(i, i + units), part: i / units })
			return pieces
		})
		const block = { name: a.name, racks, columns: Math.min(columns, Math.max(1, racks.length)) }
		const w = width(block.columns)
		if (lines.length && used + gap + w <= total && racks.length <= columns) {
			lines[lines.length - 1].push(block)
			used += gap + w
		} else {
			lines.push([block])
			// nothing beside one that takes several rows
			used = racks.length > columns ? total : w
		}
	}
	return lines
}
