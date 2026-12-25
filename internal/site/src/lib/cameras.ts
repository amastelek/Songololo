/** The cameras of the IOT app, as GET /api/beszel/iot returns them (internal/hub/iot.go). */

export type CameraStatus = "ok" | "refused" | "locked" | "offline" | "error" | "nologin" | "noapi" | ""

export interface CameraStream {
	channel: number
	name?: string
	main?: boolean
	codec?: string
	width?: number
	height?: number
	fps?: number
	kbps?: number
}

export interface CameraInfo {
	name?: string
	model?: string
	type?: string
	serial?: string
	firmware?: string
	firmwareDate?: string
	hardware?: string
	uptime?: number
	cpu?: number
	mem?: number
	/** seconds the camera's clock is ahead */
	drift?: number
	ntp?: boolean
	ntpServer?: string
	mask?: string
	gateway?: string
	dhcp?: boolean
	streams?: CameraStream[]
	storage?: { name?: string; status?: string; bad?: boolean; total?: number; free?: number }[]
	channels?: { id: number; name?: string; ip?: string; online?: boolean }[]
	https?: boolean
}

export interface Camera {
	id: string
	mac: string
	system: string
	ip: string
	vendor: string
	status: CameraStatus
	error?: string
	login?: string
	checked: number
	read: number
	comment?: string
	switch?: string
	port?: string
	icon?: string
	info?: CameraInfo
}

export interface CameraList {
	devices: Camera[]
	logins: number
	done: number
	total: number
	next: number
	oldAgents: string[] | null
	needs: string
}

/** a clock further off than this makes recordings hard to match */
export const DRIFT_LIMIT = 60

/** your comment on the node, else the name set on the camera */
export const cameraName = (c: Camera) => c.comment || c.info?.name || ""

export const clockOff = (c: Camera) => Math.abs(c.info?.drift ?? 0) > DRIFT_LIMIT
export const storageBad = (c: Camera) => !!c.info?.storage?.some((s) => s.bad)
export const channelsDown = (c: Camera) => c.info?.channels?.filter((ch) => !ch.online).length ?? 0

export type CameraFilter = "all" | "ok" | "problem" | "login" | "offline" | "noapi"

/** which filter a camera falls under, besides "all"; readable ones can also have a problem */
export function cameraGroups(c: Camera): CameraFilter[] {
	switch (c.status) {
		case "ok":
			return clockOff(c) || storageBad(c) || channelsDown(c) > 0 ? ["ok", "problem"] : ["ok"]
		case "refused":
		case "locked":
		case "nologin":
			return ["login"]
		case "offline":
		case "error":
			return ["offline"]
		case "noapi":
			return ["noapi"]
	}
	return []
}

/** "2d 3h", "5 min", "12 s": the size of a clock's error */
export function driftText(seconds: number): string {
	const s = Math.abs(Math.round(seconds))
	if (s < 60) return `${s} s`
	if (s < 3600) return `${Math.round(s / 60)} min`
	const h = Math.floor(s / 3600)
	if (h < 24) return `${h} h ${Math.round((s % 3600) / 60)} min`
	return `${Math.floor(h / 24)} d ${h % 24} h`
}

const numbers = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" })

export type CameraSort = "name" | "vendor" | "status" | "firmware" | "video" | "clock" | "storage" | "uptime" | "port"

const rank: Record<string, number> = { offline: 0, error: 1, locked: 2, refused: 3, nologin: 4, "": 5, ok: 6, noapi: 7 }

function sortValue(c: Camera, by: CameraSort): string | number | undefined {
	const main = c.info?.streams?.[0]
	switch (by) {
		case "name":
			return cameraName(c) || undefined
		case "vendor":
			return `${c.vendor} ${c.info?.model ?? ""}`
		case "status":
			return rank[c.status]
		case "firmware":
			return c.info?.firmware
		case "video":
			return main?.width && main.height ? main.width * main.height : undefined
		case "clock":
			return c.info?.drift === undefined ? undefined : Math.abs(c.info.drift)
		case "storage":
			return c.info?.storage?.length ? (storageBad(c) ? 0 : 1) : undefined
		case "uptime":
			return c.info?.uptime || undefined
		case "port":
			return c.switch ? `${c.switch} ${c.port}` : undefined
	}
}

/** sorted, those without a value last whichever way */
export function sortCameras(list: Camera[], by: CameraSort, down: boolean): Camera[] {
	return [...list].sort((a, b) => {
		const x = sortValue(a, by)
		const y = sortValue(b, by)
		if (x === undefined || y === undefined) {
			if (x !== y) return x === undefined ? 1 : -1
		} else {
			const d = typeof x === "number" && typeof y === "number" ? x - y : numbers.compare(String(x), String(y))
			if (d) return down ? -d : d
		}
		return numbers.compare(a.ip, b.ip)
	})
}

/** the words of a search, all of them, in anything shown about a camera */
export function matchCamera(c: Camera, search: string): boolean {
	const i = c.info
	const text = [c.ip, c.mac, c.vendor, c.comment, c.switch, c.port, c.error, i?.name, i?.model, i?.type, i?.serial, i?.firmware, i?.firmwareDate]
		.filter(Boolean)
		.join(" ")
		.toLowerCase()
	return search
		.toLowerCase()
		.split(/\s+/)
		.every((w) => text.includes(w))
}
