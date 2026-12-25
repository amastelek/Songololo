import { expect, test } from "bun:test"
import { type Camera, cameraGroups, cameraName, driftText, matchCamera, sortCameras } from "./cameras"

const cam = (ip: string, more: Partial<Camera> = {}): Camera => ({
	id: ip, mac: `aa:${ip}`, system: "s", ip, vendor: "Dahua", status: "ok", checked: 0, read: 0, ...more,
})

test("groups", () => {
	expect(cameraGroups(cam("1", { info: { drift: 30 } }))).toEqual(["ok"])
	expect(cameraGroups(cam("1", { info: { drift: -61 } }))).toEqual(["ok", "problem"])
	expect(cameraGroups(cam("1", { info: { storage: [{ bad: true }] } }))).toEqual(["ok", "problem"])
	expect(cameraGroups(cam("1", { info: { channels: [{ id: 1 }] } }))).toEqual(["ok", "problem"])
	expect(cameraGroups(cam("1", { status: "locked" }))).toEqual(["login"])
	expect(cameraGroups(cam("1", { status: "" }))).toEqual([])
})

test("sorting: by number, without a value last", () => {
	const list = [cam("10.0.0.10"), cam("10.0.0.9", { info: { drift: -500 } }), cam("10.0.0.2", { info: { drift: 5 } })]
	expect(sortCameras(list, "clock", true).map((c) => c.ip)).toEqual(["10.0.0.9", "10.0.0.2", "10.0.0.10"])
	expect(sortCameras(list, "clock", false).map((c) => c.ip)).toEqual(["10.0.0.2", "10.0.0.9", "10.0.0.10"])
	expect(sortCameras(list, "name", false).map((c) => c.ip)).toEqual(["10.0.0.2", "10.0.0.9", "10.0.0.10"])
})

test("names, search and clocks", () => {
	expect(cameraName(cam("1", { comment: "Front", info: { name: "IPC" } }))).toBe("Front")
	expect(matchCamera(cam("10.0.0.2", { info: { firmware: "V5.7" } }), "dahua v5")).toBe(true)
	expect(matchCamera(cam("10.0.0.2"), "dahua hik")).toBe(false)
	expect([12, -300, 7500, 190000].map(driftText)).toEqual(["12 s", "5 min", "2 h 5 min", "2 d 4 h"])
})
