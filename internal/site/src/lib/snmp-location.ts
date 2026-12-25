/**
 * The SNMP location (sysLocation) in the form Building.Area.Placement, such as
 * RandviewDC.CarrierHotel.JanitorRack (fork addition).
 */
export const LEVELS = ["building", "area", "placement"] as const
export type LocationLevel = (typeof LEVELS)[number]
export type SnmpLocation = Record<LocationLevel, string>

/** null when it isn't in that form: empty, "Default", or without a dot. A missing part is "". */
export function parseLocation(raw?: string): SnmpLocation | null {
	const parts = (raw ?? "").split(".").map((p) => p.trim())
	// a building has a letter: coordinates and addresses have dots too
	if (parts.length < 2 || !/\p{L}/u.test(parts[0]) || !parts.slice(1).some(Boolean)) return null
	// a dot further on belongs to the placement
	return { building: parts[0], area: parts[1], placement: parts.slice(2).filter(Boolean).join(".") }
}

/** chosen values per level; none chosen means any. "" stands for not defined. */
export type LocationFilter = Record<LocationLevel, string[]>
export const NO_LOCATION_FILTER: LocationFilter = { building: [], area: [], placement: [] }

/** RandviewDC and randviewdc are the same place */
const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase()

/** whether a location passes the filter on the levels above upTo, or on all of them */
export function matchesLocation(raw: string | undefined, filter: LocationFilter, upTo: LocationLevel | null = null): boolean {
	const loc = parseLocation(raw)
	for (const level of LEVELS) {
		if (level === upTo) return true
		const chosen = filter[level]
		if (chosen.length && !chosen.some((c) => same(c, loc?.[level] ?? ""))) return false
	}
	return true
}

export interface LocationOption {
	value: string
	count: number
}

/** what there is to choose: areas within the chosen buildings, placements within the chosen areas */
export function locationOptions(raws: (string | undefined)[], filter: LocationFilter): Record<LocationLevel, LocationOption[]> {
	const out = {} as Record<LocationLevel, LocationOption[]>
	for (const level of LEVELS) {
		const found = new Map<string, LocationOption>()
		for (const raw of raws) {
			if (!matchesLocation(raw, filter, level)) continue
			const value = parseLocation(raw)?.[level] ?? ""
			const o = found.get(value.toLowerCase())
			if (o) o.count++
			else found.set(value.toLowerCase(), { value, count: 1 })
		}
		// by name, not defined last
		out[level] = [...found.values()].sort(
			(a, b) => Number(!a.value) - Number(!b.value) || a.value.localeCompare(b.value, undefined, { numeric: true })
		)
	}
	return out
}

/** adds or removes a value, and drops choices further down that are no longer on offer */
export function toggleLocation(raws: (string | undefined)[], filter: LocationFilter, level: LocationLevel, value: string): LocationFilter {
	const on = filter[level].some((v) => same(v, value))
	const next = { ...filter, [level]: on ? filter[level].filter((v) => !same(v, value)) : [...filter[level], value] }
	for (const below of LEVELS.slice(LEVELS.indexOf(level) + 1)) {
		const offered = locationOptions(raws, next)[below]
		next[below] = next[below].filter((v) => offered.some((o) => same(o.value, v)))
	}
	return next
}
