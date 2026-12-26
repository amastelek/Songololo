import { t } from "@lingui/core/macro"
import { getPagePath } from "@nanostores/router"
import { CctvIcon, CircleHelpIcon } from "lucide-react"
import { useEffect, useMemo, useState } from "react"
import { DeviceWebLink } from "@/components/device-web-link"
import { OutageTicker, useOutages } from "@/components/home/outage-ticker"
import { VendorIcon, useVendorIcons } from "@/components/nodes/vendor-icon"
import { $router, Link } from "@/components/router"
import { PolledAgo } from "@/components/snmp-table/polled-ago"
import { DeviceTypeIcon } from "@/components/snmp-table/device-type"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { pb } from "@/lib/api"
import { type DeviceStatus, type Rag, type StatusCategory, statusCategories } from "@/lib/device-status"
import { deviceTypeLabels, snmpDeviceType } from "@/lib/snmp"
import { cn, secondsToString } from "@/lib/utils"

/**
 * Red, amber or green for every SNMP device, per category, as small as it can be read (fork
 * addition). The colour comes from the SNMP poll and the device's ping together.
 */

export const DOT: Record<Rag, string> = {
	red: "bg-red-500 ring-1 ring-red-500/50 ring-offset-1 ring-offset-card",
	amber: "bg-amber-500",
	green: "bg-green-600 dark:bg-green-500",
	none: "bg-muted-foreground/30",
}
export const TEXT: Record<Rag, string> = {
	red: "text-red-600 dark:text-red-400",
	amber: "text-amber-600 dark:text-amber-400",
	green: "text-green-600 dark:text-green-500",
	none: "text-muted-foreground",
}

const percent = (v: number) => `${v >= 99.995 ? "100" : v.toFixed(2)}%`
const ms = (us: number) => `${(us / 1000).toFixed(us < 10_000 ? 1 : 0)} ms`

function uptime(s: number) {
	return secondsToString(s, s >= 2 * 86400 ? "day" : s >= 2 * 3600 ? "hour" : "minute")
}

/** a link to the camera in the IOT app, when that can read it */
function CameraLink({ d, children, className }: { d: DeviceStatus; children: React.ReactNode; className?: string }) {
	return (
		<Link href={`${getPagePath($router, "iot")}?camera=${encodeURIComponent(d.base_mac)}`} className={cn("underline-offset-2", className)}>
			{children}
		</Link>
	)
}

export function DeviceDetails({ d }: { d: StatusCategory["devices"][number] }) {
	const p = d.ping
	const answered = p && !p.never && [
		p.hour !== undefined && `${t`1 h`} ${percent(p.hour)}`,
		p.day !== undefined && `${t`24 h`} ${percent(p.day)}`,
		p.month !== undefined && `${t`30 d`} ${percent(p.month)}`,
	].filter(Boolean)
	const camera = d.devType === "camera" && !d.device
	return (
		<div className="text-xs leading-relaxed">
			<div className="font-semibold text-sm">
				{camera && d.readable ? (
					<CameraLink d={d} className="hover:underline">
						{d.name}
					</CameraLink>
				) : (
					d.name
				)}
			</div>
			<div className="text-muted-foreground">
				{[d.host, ...d.alts].filter(Boolean).map((host, i) => (
					<span key={host}>
						{i > 0 && ", "}
						<DeviceWebLink host={host} className="underline decoration-muted-foreground/50 underline-offset-2 hover:text-foreground" />
					</span>
				))}
			</div>
			<div className={cn("font-medium", TEXT[d.rag])}>{d.reasons?.join(". ") || t`Up`}</div>
			{d.status === "up" && d.uptime > 0 && <div>{t`Uptime ${uptime(d.uptime)}`}</div>}
			{!!d.polled && (
				<div>
					<PolledAgo polled={d.polled} />
				</div>
			)}
			{/* a camera: the switch port it is on */}
			{camera && d.location && <div>{d.location}</div>}
			{p?.never ? (
				<div className="text-muted-foreground">{t`Doesn't answer pings`}</div>
			) : p ? (
				<>
					<div>{p.ok ? (p.us ? t`Ping ${ms(p.us)}` : t`Ping answered`) : t`Ping not answered`}</div>
					{answered && answered.length > 0 && <div>{t`Pings answered: ${answered.join(" · ")}`}</div>}
				</>
			) : null}
			{camera &&
				(d.readable ? (
					<CameraLink d={d} className={cn("mt-1 inline-flex items-center gap-1.5 font-medium underline", TEXT.green)}>
						<CctvIcon className="size-4" />
						{t`Open in the IOT app`}
					</CameraLink>
				) : (
					<div className="mt-1 flex items-center gap-1.5 text-muted-foreground">
						<CctvIcon className="size-4" />
						{t`Not readable in the IOT app`}
					</div>
				))}
		</div>
	)
}

function Category({ c, icon, label = deviceTypeLabels[c.type]?.() ?? t`Other` }: { c: StatusCategory; icon?: React.ReactNode; label?: string }) {
	const count = (r: Rag) => c.devices.filter((d) => d.rag === r).length
	const parts = (
		[
			["red", t`red`],
			["amber", t`amber`],
			["green", t`green`],
			["none", t`no data`],
		] as const
	).filter(([r]) => count(r) > 0)
	return (
		<div className="flex items-center gap-1">
			<Tooltip>
				<TooltipTrigger asChild>
					<span className={cn("inline-flex items-center gap-1 [&_svg]:text-current [&>*]:pointer-events-none", TEXT[c.rag])} role="img" aria-label={label}>
						{icon ?? (c.type === "other" ? <CircleHelpIcon className="size-3.5" /> : <DeviceTypeIcon type={c.type} className="size-3.5" />)}
					</span>
				</TooltipTrigger>
				<TooltipContent>
					<span className="font-semibold">{label}</span> ({c.devices.length}):{" "}
					{parts.map(([r, name], i) => (
						<span key={r}>
							{i > 0 && ", "}
							<span className={TEXT[r]}>
								{count(r)} {name}
							</span>
						</span>
					))}
				</TooltipContent>
			</Tooltip>
			<div className="flex flex-wrap gap-[3px]">
				{c.devices.map((d) => (
					<Tooltip key={d.id}>
						<TooltipTrigger asChild>
							{/* the padding gives a small dot a larger area to hover */}
							<span className="-m-[1.5px] p-[1.5px]" role="img" aria-label={`${d.name}: ${d.rag}`}>
								<span className={cn("block size-2.5 rounded-[2.5px]", DOT[d.rag])} />
							</span>
						</TooltipTrigger>
						{/* without a label the content, link and all, is there a second time for screen readers */}
						<TooltipContent aria-label={[d.name, d.host, d.reasons?.join(". ") || t`Up`].join(", ")}>
							<DeviceDetails d={d} />
						</TooltipContent>
					</Tooltip>
				))}
			</div>
		</div>
	)
}

/** the devices of an address, again every half minute */
function useStatuses(path: string) {
	const [list, setList] = useState<DeviceStatus[]>([])
	useEffect(() => {
		const load = () =>
			pb
				.send<DeviceStatus[]>(path, { requestKey: path })
				.then(setList)
				.catch(() => {})
		load()
		const i = setInterval(load, 30_000)
		return () => clearInterval(i)
	}, [path])
	return list
}

function StatusRow({ label, children }: { label: string; children: React.ReactNode }) {
	return (
		<div className="mb-4 rounded-lg border bg-card overflow-hidden flex items-stretch">
			<div className="flex items-center justify-center min-w-[6.5rem] whitespace-nowrap px-3 py-2 bg-muted/50 text-[0.7rem] font-semibold uppercase tracking-wide text-muted-foreground shrink-0 border-e">
				{label}
			</div>
			<div className="flex flex-1 min-w-0 flex-wrap items-center gap-x-3.5 gap-y-1.5 px-3 py-2">{children}</div>
		</div>
	)
}

export function DeviceStatusBar() {
	const list = useStatuses("/api/beszel/device-status")
	const categories = useMemo(() => statusCategories(list, Object.keys(deviceTypeLabels), snmpDeviceType), [list])
	const outages = useOutages()
	if (categories.length === 0 && outages.length === 0) return null
	return (
		<StatusRow label="RAG INFRA">
			{categories.map((c) => (
				<Category key={c.type} c={c} />
			))}
			{outages.length > 0 && <OutageTicker list={outages} />}
		</StatusRow>
	)
}

/** the same for the cameras among the nodes, by maker, from their pings */
export function IotStatusBar() {
	const list = useStatuses("/api/beszel/iot-status")
	const icons = useVendorIcons()
	const makers = useMemo(() => statusCategories(list, [...new Set(list.map((d) => d.vendor))].sort(), (d) => d.vendor), [list])
	if (makers.length === 0) return null
	return (
		<StatusRow label="RAG IOT">
			{makers.map((c) => (
				<Category
					key={c.type}
					c={c}
					label={`${c.type} · ${deviceTypeLabels.camera?.() ?? ""}`}
					icon={
						<>
							<DeviceTypeIcon type="camera" className="size-3.5" />
							<VendorIcon vendor={c.type} code={c.devices[0]?.icon} icons={icons} />
						</>
					}
				/>
			))}
		</StatusRow>
	)
}
