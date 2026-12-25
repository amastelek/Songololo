import { expect, test } from "bun:test"
import { arrange, cleanName, layOut, locationOf, planRename, validName } from "./buildings"
import { parseLocation } from "./snmp-location"

const dev = (id: string, location: string) => ({ id, location })
const devices = [
	dev("sw1", "RandviewDC.CarrierHotel.JanitorRack"),
	dev("ups", "randviewdc.carrierhotel.janitorrack"),
	dev("r10", "RandviewDC.IDC1.Rack10"),
	dev("r2", "RandviewDC.IDC1.Rack2"),
	dev("loose", "RandviewDC.IDC1"),
	dev("ap", "Default"),
]
const places = [
	{ id: "p1", building: "RandviewDC", area: "IDC1", placement: "Rack3" },
	{ id: "p2", building: "RandviewDC", area: "IDC2", placement: "" },
	{ id: "p3", building: "Teraco", area: "", placement: "" },
]

test("everything in its place", () => {
	const { buildings, unplaced } = arrange(devices, places)
	expect(unplaced.map((d) => d.id)).toEqual(["ap"])
	expect(buildings.map((b) => [b.name, b.areas.map((a) => a.name)])).toEqual([
		["RandviewDC", ["CarrierHotel", "IDC1", "IDC2"]],
		["Teraco", []],
	])
	expect(buildings[0].areas[0].placements).toHaveLength(1)
	expect(buildings[0].areas[0].placements[0].devices.map((d) => d.id)).toEqual(["sw1", "ups"])
	expect(buildings[0].areas[1].placements.map((p) => [p.name, p.devices.length])).toEqual([["Rack2", 1], ["Rack3", 0], ["Rack10", 1], ["", 1]])
})

test("names", () => {
	expect(cleanName("area", " Carrier.Hotel  1 ")).toBe("Carrier-Hotel 1")
	expect(cleanName("placement", "Rack 1.U20.")).toBe("Rack 1.U20")
	expect(validName("building", "12")).toBe(false)
	expect(parseLocation(locationOf("DC", "IDC1", ""))).toEqual({ building: "DC", area: "IDC1", placement: "" })
	expect(parseLocation(locationOf("DC", "", "Rack1"))).toEqual({ building: "DC", area: "", placement: "Rack1" })
})

test("renaming takes devices and places along", () => {
	const at = { building: "RandviewDC", area: "IDC1", placement: "" }
	const plan = planRename(devices, places, at, "area", "Hall 1")
	expect(plan.move.map((m) => [m.device.id, m.location])).toEqual([
		["r10", "RandviewDC.Hall 1.Rack10"],
		["r2", "RandviewDC.Hall 1.Rack2"],
		["loose", "RandviewDC.Hall 1"],
	])
	expect(plan.update).toEqual([{ ...places[0], area: "Hall 1" }])
	const taken = [...places, { id: "p4", building: "RandviewDC", area: "Hall 1", placement: "Rack3" }]
	expect(planRename(devices, taken, at, "area", "Hall 1").remove.map((p) => p.id)).toEqual(["p1"])
})

test("set out for paper", () => {
	const area = (name: string, ...racks: number[]) => ({
		name,
		placements: racks.map((n, i) => ({ name: `R${i}`, devices: Array.from({ length: n }, (_, k) => k) })),
	})
	const lines = layOut([area("a", 1, 0), area("b", 2), area("big", 1, 1, 1, 1, 1), area("c"), area("long", 5)], 4, 2, (c) => c * 10, 40, 1)
	expect(lines.map((l) => l.map((b) => `${b.name}${b.columns}`))).toEqual([["a2", "b1"], ["big4"], ["c1"], ["long3"]])
	const long = lines[3][0].racks
	expect(long.map((r) => [r.part, r.devices.length])).toEqual([[0, 2], [1, 2], [2, 1]])
	expect(lines[0][0].racks[1].devices).toEqual([]) // an empty rack is drawn too
})
