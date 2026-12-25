/* SNMP poller helpers (fork addition) */
import { t } from "@lingui/core/macro"
import { pb } from "@/lib/api"
import { decimalString, formatBytes } from "@/lib/utils"
import type { SnmpDeviceRecord, SnmpDiscoveryState, SnmpNodeRecord } from "@/types"

/** Fields of snmp_nodes for tables (without the large JSON lists) */
export const snmpNodeListFields =
	"id,system,device,name,host,status,profiles,model,vendor,sysDescr,sysName,location,uptime,summary,netIn,netOut,ifUp,ifTotal,pollMs,polled,error,updated,devType,serial,base_mac"

export const snmpProfileLabels: Record<string, string> = {
	"apc-rpdu2": "APC PDU",
	"apc-rpdu": "APC PDU (1st gen)",
	"apc-isx": "APC/Schneider panel",
	liebert: "Liebert",
	pcoweb: "Airedale/pCOWeb",
	mikrotik: "MikroTik",
	"unifi-ap": "UniFi AP",
	"cisco-env": "Cisco",
	printer: "Printer",
	modbus: "PowerLogic (Modbus)",
}

/**
 * What a polled device is (fork addition): the agent sends it (devType); for older
 * agents a guess from the same words. Keep in step with agent/snmppoll/devtype.go.
 */
export const deviceTypeLabels: Record<string, () => string> = {
	router: () => t`Router`,
	firewall: () => t`Firewall`,
	switch: () => t`Switch`,
	ap: () => t`Access point`,
	pdu: () => t`PDU`,
	power: () => t`Power distribution`,
	ups: () => t`UPS`,
	meter: () => t`Power meter`,
	cooling: () => t`Cooling`,
	sensor: () => t`Environment sensor`,
	gateway: () => t`Gateway`,
	printer: () => t`Printer`,
	camera: () => t`Camera`,
	storage: () => t`Storage`,
	server: () => t`Server`,
	plc: () => t`PLC`,
}

const typeGuesses: [RegExp, string][] = [
	[/fortigate|fortinet|palo ?alto|pan-os|sonicwall|\bASA ?\d|firepower|pfsense|opnsense|watchguard|sophos|check ?point|\bSRX ?\d/i, "firewall"],
	[/\bEGX ?\d|link ?150|com'?x|modbus gateway|nport|serial (device )?server/i, "gateway"],
	[/\bAKCP\b|sensorprobe|securityprobe|netbotz|environmental monitor|RT Systems/i, "sensor"],
	[/smart-?ups|symmetra|\bUPS\b|galaxy ?\d|powerware|eaton 9/i, "ups"],
	[/rack ?pdu|\bePDU\b|\bPDU\b|raritan|server technology|sentry/i, "pdu"],
	[/transfer switch|\bATS\b|power distribution|\bPDP\b|busway|\bRPP\b|\bISX\b|infrastruxure/i, "power"],
	[/power ?meter|\bPM ?\d{3,4}\b|\biEM ?\d|\bION ?\d|energy meter/i, "meter"],
	[/liebert|airedale|pcoweb|carel|stulz|uniflair|\bCRAC\b|chiller|cooling/i, "cooling"],
	[/printer|laserjet|officejet|imagerunner|\biR-?ADV|bizhub|ecosys|workcentre|\bMFP\b/i, "printer"],
	[/hikvision|dahua|uniview|vivotek|mobotix|avigilon|hanwha|reolink|geovision|tiandy|ip camera|\bNVR\b|\bDVR\b|network camera/i, "camera"],
	[/synology|diskstation|qnap|netapp|truenas|\bNAS\b/i, "storage"],
	[/\bU(AP|6|7)[- ]|unifi ap|\bUAP\b|aironet|access point/i, "ap"],
	[/\bUDM\b|dream machine|\bUSG\b|\bUXG\b|\bUCG\b|edgerouter|\bISR ?\d|\bASR ?\d|routeros|\bCCR\d/i, "router"],
	[/\bC(2950|2960|2970|3[5-9][0-9]0|4500|6500|6800|9[2-6]00|1000)[A-Z0-9]*[ -]|\bCAT[39]K|\bIE[- ]?\d{4}/i, "switch"],
	[/\bC(8[0-9]0|1[19][0-9]{2}|29[0-5]1|39[0-5]5|4[34][0-9]1)\b|\bISR4/i, "router"],
	[/\bUSW\b|\bUS-\d|\bWS-C|catalyst|nexus|\bC9[23]00|\bSG\d{3}|\bCBS\d{3}|\bCRS\d|procurve|\bFL SWITCH\b|edgeswitch|\bswitch\b/i, "switch"],
	[/\bAXC ?[A-Z]? ?\d{4}\b|PLCnext|\bILC ?\d{3}|SIMATIC|\b6ES7|\bS7-\d{3,4}|ControlLogix|CompactLogix|\b17(56|69)-|Modicon|TwinCAT|Beckhoff|WAGO/i, "plc"],
	[/windows|hardware: (intel|amd)|esxi|vmware|proxmox|idrac|supermicro|poweredge|proliant/i, "server"],
]

const profileTypes: Record<string, string> = {
	"unifi-ap": "ap",
	"apc-rpdu2": "pdu",
	"apc-rpdu": "pdu",
	"apc-isx": "power",
	liebert: "cooling",
	pcoweb: "cooling",
	printer: "printer",
	modbus: "meter",
}

/** the device's type: from the agent, else guessed from its profiles and words */
export function snmpDeviceType(
	node: Pick<SnmpNodeRecord, "profiles" | "vendor" | "model" | "sysDescr" | "name"> & { devType?: string }
): string {
	if (node.devType) return node.devType
	for (const p of (node.profiles || "").split(",")) if (profileTypes[p]) return profileTypes[p]
	const own = `${node.model} ${node.sysDescr} ${node.vendor}`
	for (const [re, type] of typeGuesses) if (re.test(own)) return type
	for (const [re, type] of typeGuesses) if (re.test(node.name)) return type
	return ""
}

/** Short device kind for a node, from its detected profiles */
export function snmpKind(node: Pick<SnmpNodeRecord, "profiles" | "vendor">): string {
	const profiles = (node.profiles || "").split(",").filter(Boolean)
	const labels = profiles.map((p) => snmpProfileLabels[p]).filter(Boolean)
	if (labels.length) return labels.join(", ")
	return node.vendor || ""
}

export function formatWatts(w?: number | null): string {
	if (w === undefined || w === null) return "-"
	if (Math.abs(w) >= 10000) return `${decimalString(w / 1000, 1)} kW`
	return `${decimalString(w, w >= 100 ? 0 : 1)} W`
}

export function formatKwh(k?: number | null, digits = 1): string {
	if (k === undefined || k === null) return "-"
	if (Math.abs(k) >= 100000) return `${decimalString(k / 1000, 1)} MWh`
	return `${k.toLocaleString(undefined, { maximumFractionDigits: digits, minimumFractionDigits: digits })} kWh`
}

/** bytes per second as bits per second, the unit network people expect */
export function formatBps(bytes?: number | null): string {
	if (!bytes) return "0 bps"
	const { value, unit } = formatBytes(bytes, true, 1 /* Unit.Bits */)
	return `${decimalString(value, value >= 10 ? 1 : 2)} ${unit}`
}

export function formatSpeed(bps?: number): string {
	if (!bps) return ""
	if (bps >= 1e9) return `${decimalString(bps / 1e9, bps % 1e9 ? 1 : 0)}G`
	if (bps >= 1e6) return `${decimalString(bps / 1e6, 0)}M`
	return `${decimalString(bps / 1e3, 0)}k`
}

export function formatValue(v?: number, unit?: string): string {
	if (v === undefined || v === null) return ""
	const digits = Number.isInteger(v) ? 0 : Math.abs(v) < 10 ? 2 : 1
	return `${v.toLocaleString(undefined, { maximumFractionDigits: digits })}${unit ? ` ${unit}` : ""}`
}

export function ymonth(date = new Date()): number {
	return date.getFullYear() * 100 + date.getMonth() + 1
}

export function prevYmonth(ym: number): number {
	const y = Math.floor(ym / 100)
	const m = ym % 100
	return m === 1 ? (y - 1) * 100 + 12 : ym - 1
}

export function nextYmonth(ym: number): number {
	const y = Math.floor(ym / 100)
	const m = ym % 100
	return m === 12 ? (y + 1) * 100 + 1 : ym + 1
}

export function ymonthLabel(ym: number): string {
	return `${Math.floor(ym / 100)}-${String(ym % 100).padStart(2, "0")}`
}

export function ymonthStart(ym: number): number {
	return new Date(Math.floor(ym / 100), (ym % 100) - 1, 1).getTime() / 1000
}

/** Extrapolate a month's kWh from what was measured between first and last sample */
export function projectKwh(kwh: number, ym: number, firstts: number, lastts: number): number | null {
	const ms = ymonthStart(ym)
	const me = ymonthStart(nextYmonth(ym))
	const t0 = Math.max(ms, firstts || ms)
	const t1 = Math.min(me, lastts || t0)
	if (t1 - t0 < 3600) return null
	return (kwh * (me - ms)) / (t1 - t0)
}

/** Ask the agent to poll settings once */
export function testSnmpTarget(system: string, target: Partial<SnmpDeviceRecord>, device?: string) {
	return pb.send<Record<string, any>>("/api/beszel/snmp/test", {
		method: "POST",
		body: { system, device: device || "", target: deviceToTarget(target) },
	})
}

/** The agent-side target shape (json tags of snmp.Target) */
export function deviceToTarget(d: Partial<SnmpDeviceRecord>) {
	return {
		id: d.id || "",
		name: d.name || "",
		host: (d.host || "").trim(),
		port: Number(d.port) || 0,
		version: d.version || "2c",
		community: d.community || "",
		user: d.user || "",
		authProto: d.authProto || "",
		authPass: d.authPass || "",
		privProto: d.privProto || "",
		privPass: d.privPass || "",
		context: d.context || "",
		interval: Number(d.interval) || 0,
		timeout: Number(d.timeout) || 0,
		modbusUnit: Number(d.modbusUnit) || 0,
		modbusReg: Number(d.modbusReg) || 0,
		modbusType: d.modbusType || "",
		modbusScale: Number(d.modbusScale) || 0,
		skipInterfaces: !!d.skipInterfaces,
		labels: d.labels || undefined,
	}
}

export interface DiscoveryCredential {
	version: "1" | "2c" | "3"
	community?: string
	user?: string
	authProto?: string
	authPass?: string
	privProto?: string
	privPass?: string
}

export function snmpDiscovery(
	system: string,
	op: "start" | "status" | "cancel",
	opts: {
		ranges?: string[]
		/** the hub fills the ranges with the addresses the Nodes app knows */
		fromNodes?: boolean
		credentials?: DiscoveryCredential[]
		neighbors?: boolean
		maxHosts?: number
		timeout?: number
		port?: number
	} = {}
) {
	return pb.send<SnmpDiscoveryState>("/api/beszel/snmp/discover", {
		method: "POST",
		body: { system, op, ...opts },
		requestKey: `snmp-discovery-${system}-${op}`,
	})
}

/** Parse "A1=Return air temperature|C|0.1" lines into pCOWeb labels */
export function parseLabels(text: string): Record<string, string> {
	const out: Record<string, string> = {}
	for (const line of text.split("\n")) {
		const [key, ...rest] = line.split("=")
		const k = key?.trim().toUpperCase()
		const v = rest.join("=").trim()
		if (k && v && /^[AID]\d+$/.test(k)) out[k] = v
	}
	return out
}

export function formatLabels(labels: Record<string, string> | null | undefined): string {
	return Object.entries(labels || {})
		.map(([k, v]) => `${k}=${v}`)
		.join("\n")
}

/** Tailwind text colour for a device's sensor status label (fork addition). */
export function sensorStatusClass(status?: string): string {
	const s = (status ?? "").toLowerCase()
	if (!s || s === "normal" || s === "no status" || s === "cleared") return "text-muted-foreground"
	if (s.includes("critical") || s.includes("error") || s.includes("alarm")) return "text-red-600 dark:text-red-400"
	if (s.includes("warning")) return "text-amber-600 dark:text-amber-500"
	return "text-muted-foreground"
}

/** Whether a sensor status is an active alert worth surfacing (fork addition). */
export function isSensorAlert(status?: string): boolean {
	const s = (status ?? "").toLowerCase()
	return s.includes("critical") || s.includes("warning") || s.includes("error") || s.includes("alarm")
}
