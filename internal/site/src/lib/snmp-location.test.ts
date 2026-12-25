import { expect, test } from "bun:test"
import { NO_LOCATION_FILTER, locationOptions, matchesLocation, parseLocation, toggleLocation } from "./snmp-location"

const raws = [
	"RandviewDC.CarrierHotel.JanitorRack",
	"randviewdc.CarrierHotel.Rack2",
	"RandviewDC.IDC1.Rack10",
	"RandviewDC.IDC1.Rack2",
	"Teraco.MMR.RackA",
	"Randview.IDC1",
	"Default",
	"RV IDC2",
	"",
]

test("Building.Area.Placement", () => {
	expect(parseLocation(raws[0])).toEqual({ building: "RandviewDC", area: "CarrierHotel", placement: "JanitorRack" })
	expect(parseLocation(" Randview . IDC1 ")).toEqual({ building: "Randview", area: "IDC1", placement: "" })
	expect(parseLocation("A.B.Rack 1.U20")?.placement).toBe("Rack 1.U20")
	for (const raw of ["Default", "RV IDC2", "", undefined, "Server room.", "-26.05, 28.02"]) expect(parseLocation(raw)).toBeNull()
})

test("options follow the levels above", () => {
	const all = locationOptions(raws, NO_LOCATION_FILTER)
	expect(all.building).toEqual([
		{ value: "Randview", count: 1 },
		{ value: "RandviewDC", count: 4 },
		{ value: "Teraco", count: 1 },
		{ value: "", count: 3 },
	])
	expect(all.placement.at(-1)).toEqual({ value: "", count: 4 }) // Randview.IDC1 has none either
	const dc = toggleLocation(raws, NO_LOCATION_FILTER, "building", "RandviewDC")
	expect(locationOptions(raws, dc).area.map((o) => o.value)).toEqual(["CarrierHotel", "IDC1"])
	const idc = toggleLocation(raws, dc, "area", "IDC1")
	expect(locationOptions(raws, idc).placement.map((o) => o.value)).toEqual(["Rack2", "Rack10"])
	expect(raws.filter((r) => matchesLocation(r, idc))).toEqual(["RandviewDC.IDC1.Rack10", "RandviewDC.IDC1.Rack2"])
	// another building doesn't have that rack
	const rack = toggleLocation(raws, idc, "placement", "Rack10")
	const teraco = toggleLocation(raws, toggleLocation(raws, rack, "building", "Teraco"), "building", "RandviewDC")
	expect(teraco).toEqual({ building: ["Teraco"], area: [], placement: [] })
})

test("without a usable location", () => {
	const none = toggleLocation(raws, NO_LOCATION_FILTER, "building", "")
	expect(raws.filter((r) => matchesLocation(r, none))).toEqual(["Default", "RV IDC2", ""])
})
