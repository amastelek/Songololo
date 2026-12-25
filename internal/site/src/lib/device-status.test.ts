import { expect, test } from "bun:test"
import { type DeviceStatus, statusCategories } from "./device-status"

const d = (id: string, devType: string, rag: DeviceStatus["rag"], extra: Partial<DeviceStatus> = {}) =>
	({ id, name: id, host: `10.0.0.${id}`, system: "s", status: rag === "red" ? "down" : "up", devType, rag, serial: "", base_mac: "", profiles: "", vendor: "", model: "", sysDescr: "", uptime: 1, ...extra }) as DeviceStatus

test("categories", () => {
	const out = statusCategories([
		d("1", "ap", "green"),
		d("2", "switch", "green"),
		d("3", "switch", "red"),
		d("4", "switch", "none"),
		d("5", "router", "green", { serial: "FOC12345" }),
		d("6", "router", "red", { serial: "FOC12345" }),
		d("7", "", "none"),
	], ["router", "switch", "ap"], (x) => x.devType)
	expect(out.map((c) => [c.type, c.rag, c.devices.map((x) => x.id)])).toEqual([
		["router", "amber", ["5"]], // the same router, not reachable at its second address
		["switch", "red", ["3", "2", "4"]],
		["ap", "green", ["1"]],
		["other", "none", ["7"]],
	])
	expect(out[0].devices[0].reasons).toEqual(["Problem at 10.0.0.6"])
})
