import { foldSnmpDuplicates } from "@/lib/snmp-dedup"

export type Rag = "red" | "amber" | "green" | "none"

/** one polled device as GET /api/beszel/device-status returns it (internal/hub/device_pings.go) */
export interface DeviceStatus {
	id: string
	system: string
	name: string
	host: string
	status: "up" | "down" | "pending"
	devType: string
	profiles: string
	vendor: string
	model: string
	sysDescr: string
	serial: string
	base_mac: string
	uptime: number
	/** when it was polled last, in ms */
	polled?: number
	/** snmp_devices id */
	device?: string
	/** Building.Area.Placement; placed when given by hand */
	location?: string
	placed?: boolean
	/** built-in icon code of the vendor */
	icon?: string
	/** a camera the IOT app can read */
	readable?: boolean
	rag: Rag
	reasons?: string[]
	ping?: { ok: boolean; never?: boolean; us?: number; hour?: number; day?: number; month?: number }
}

export interface StatusCategory {
	type: string
	rag: Rag
	devices: (DeviceStatus & { alts: string[] })[]
}

export const order: Rag[] = ["red", "amber", "green", "none"]
/** the worst colour; no data only when there is nothing else */
export const worst = (rags: Rag[]) => order.find((r) => rags.includes(r)) ?? "none"

/** devices per category, worst first; one device with several addresses counts once */
export function statusCategories(
	list: DeviceStatus[],
	types: string[],
	typeOf: (d: DeviceStatus) => string
): StatusCategory[] {
	const byAddress = new Map(list.map((d) => [`${d.system}|${d.host}`, d]))
	const groups = new Map<string, StatusCategory["devices"]>()
	for (const d of foldSnmpDuplicates(list)) {
		const alts = (d as { _altHosts?: string[] })._altHosts ?? []
		const device = { ...d, alts }
		// it works, but not at every address
		const failing = alts.filter((h) => ["red", "amber"].includes(byAddress.get(`${d.system}|${h}`)?.rag ?? ""))
		if (device.rag === "green" && failing.length) {
			device.rag = "amber"
			device.reasons = [`Problem at ${failing.join(", ")}`]
		}
		const type = typeOf(d)
		const key = types.includes(type) ? type : "other"
		groups.set(key, [...(groups.get(key) ?? []), device])
	}
	return [...types, "other"]
		.filter((t) => groups.has(t))
		.map((type) => {
			const devices = groups.get(type) ?? []
			devices.sort((a, b) => order.indexOf(a.rag) - order.indexOf(b.rag) || a.name.localeCompare(b.name, undefined, { numeric: true }))
			return { type, devices, rag: worst(devices.map((d) => d.rag)) }
		})
}
