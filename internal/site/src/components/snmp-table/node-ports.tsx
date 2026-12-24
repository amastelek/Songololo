import { Trans, useLingui } from "@lingui/react/macro"
import { ChevronDownIcon, ChevronRightIcon, ArrowLeftRightIcon } from "lucide-react"
import { type ReactNode, useEffect, useState } from "react"
import { CommentButton } from "@/components/comment-button"
import { ifCommentKey } from "@/lib/comments"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { VendorIcon, useVendorIcons } from "@/components/nodes/vendor-icon"
import { Separator } from "@/components/ui/separator"
import { pb } from "@/lib/api"
import { formatBps, formatSpeed } from "@/lib/snmp"
import { cn, formatRelativeTime } from "@/lib/utils"
import type { SnmpInterface, SnmpNodeRecord } from "@/types"

/**
 * Interfaces of an SNMP device with the MACs each port has learned (click the count for
 * the list), and the device's LLDP/CDP neighbours. Data from the hub's
 * /api/beszel/snmp/device/{id}/ports, built from the tables the agent sends every 10 minutes.
 */

interface PortMac {
	mac: string
	vlan?: number
	vendor: string
	icon?: string
	ip?: string
	here: boolean
	placedOn?: string
	placedPort?: string
	infra?: boolean
}

interface Neighbour {
	ifIndex: number
	port: string
	proto: string
	name: string
	remPort?: string
	addr?: string
	desc?: string
	mac?: string
	deviceId?: string
}

interface PortsData {
	at: number
	ports: Record<string, PortMac[]>
	neighbours: Neighbour[]
}

const operStatus: Record<number, string> = {
	1: "up",
	2: "down",
	3: "testing",
	4: "unknown",
	5: "dormant",
	6: "not present",
	7: "lower down",
}

function useDevicePorts(deviceId: string | undefined, open: boolean) {
	const [data, setData] = useState<PortsData | null>(null)
	useEffect(() => {
		if (!open || !deviceId) return
		let live = true
		const load = () =>
			pb
				.send<PortsData>(`/api/beszel/snmp/device/${deviceId}/ports`, {})
				.then((d) => live && setData(d))
				.catch(() => live && setData((d) => d ?? { at: 0, ports: {}, neighbours: [] }))
		load()
		const id = setInterval(load, 60_000)
		return () => {
			live = false
			clearInterval(id)
		}
	}, [deviceId, open])
	return data
}

function Section({ title, children, note }: { title: string; children: ReactNode; note?: ReactNode }) {
	return (
		<div className="mt-5">
			<div className="flex items-baseline justify-between gap-3 mb-2">
				<h3 className="font-medium">{title}</h3>
				{note && <span className="text-xs text-muted-foreground">{note}</span>}
			</div>
			<Separator className="mb-2" />
			{children}
		</div>
	)
}

export function PortSections({ node, open }: { node: SnmpNodeRecord; open: boolean }) {
	const { t } = useLingui()
	const data = useDevicePorts(node.device, open)
	const icons = useVendorIcons()
	const [expanded, setExpanded] = useState<Record<number, boolean>>({})
	const ports = data?.ports ?? {}
	const neighbours = data?.neighbours ?? []
	const byPort = new Map<number, Neighbour[]>()
	for (const nb of neighbours) byPort.set(nb.ifIndex, [...(byPort.get(nb.ifIndex) ?? []), nb])
	const hasMacs = Object.keys(ports).length > 0
	const ifaces = node.interfaces ?? []
	const known = new Set(ifaces.map((i) => i.i))
	const age = data?.at ? formatRelativeTime(Math.round((Date.now() - data.at) / 1000)) : ""
	const note = data?.at ? (
		<Trans>MAC and neighbour tables from {age}</Trans>
	) : data ? (
		<Trans>MAC and neighbour tables arrive within 10 minutes</Trans>
	) : null

	return (
		<>
			{ifaces.length > 0 && (
				<Section title={t`Interfaces`} note={note}>
					<div className="overflow-x-auto border rounded-md">
						<table className="w-full text-sm">
							<thead>
								<tr className="border-b text-left [&>th]:px-2 [&>th]:py-1.5 [&>th]:font-medium [&>th]:text-muted-foreground">
									<th>
										<Trans>Interface</Trans>
									</th>
									<th>
										<Trans>Status</Trans>
									</th>
									<th>
										<Trans>Speed</Trans>
									</th>
									<th>In</th>
									<th>Out</th>
									<th>
										<Trans>Errors</Trans>
									</th>
									{hasMacs && (
										<th className="text-end!">
											<Trans>Nodes</Trans>
										</th>
									)}
								</tr>
							</thead>
							<tbody>
								{ifaces.map((i) => (
									<InterfaceRow
										key={i.i}
										i={i}
										macs={ports[String(i.i)]}
										neighbours={byPort.get(i.i)}
										showMacs={hasMacs}
										open={!!expanded[i.i]}
										onToggle={() => setExpanded({ ...expanded, [i.i]: !expanded[i.i] })}
										icons={icons}
										device={node.device}
										system={node.system}
										deviceName={node.name}
									/>
								))}
							</tbody>
						</table>
					</div>
					{hasMacs && Object.keys(ports).some((k) => !known.has(Number(k))) && (
						<p className="text-xs text-muted-foreground mt-1.5">
							<Trans>Some MACs are on bridge ports that don't match an interface and aren't shown.</Trans>
						</p>
					)}
				</Section>
			)}

			{neighbours.length > 0 && (
				<Section title={t`Neighbours (LLDP / CDP)`}>
					<div className="overflow-x-auto border rounded-md">
						<table className="w-full text-sm">
							<thead>
								<tr className="border-b text-left [&>th]:px-2 [&>th]:py-1.5 [&>th]:font-medium [&>th]:text-muted-foreground">
									<th>
										<Trans>Local port</Trans>
									</th>
									<th>
										<Trans>Neighbour</Trans>
									</th>
									<th>
										<Trans>Its port</Trans>
									</th>
									<th>
										<Trans>Address</Trans>
									</th>
									<th>
										<Trans>Platform</Trans>
									</th>
									<th />
								</tr>
							</thead>
							<tbody>
								{neighbours.map((nb, k) => (
									<tr key={k} className="border-b last:border-0 [&>td]:px-2 [&>td]:py-1.5 align-top">
										<td className="whitespace-nowrap">{nb.port || nb.ifIndex}</td>
										<td className="whitespace-nowrap font-medium">
											{nb.name || nb.mac}
											{nb.deviceId && (
												<span className="ms-1.5 text-[0.7rem] font-normal px-1.5 py-0.5 rounded bg-muted text-muted-foreground">
													<Trans>polled</Trans>
												</span>
											)}
										</td>
										<td className="whitespace-nowrap">{nb.remPort}</td>
										<td className="whitespace-nowrap font-mono text-[0.8rem]">{nb.addr}</td>
										<td className="text-muted-foreground min-w-48">{nb.desc}</td>
										<td className="text-xs text-muted-foreground uppercase">{nb.proto}</td>
									</tr>
								))}
							</tbody>
						</table>
					</div>
				</Section>
			)}
		</>
	)
}

function InterfaceRow({
	i,
	macs,
	neighbours,
	showMacs,
	open,
	onToggle,
	icons,
	device,
	system,
	deviceName,
}: {
	device: string
	system: string
	deviceName: string
	i: SnmpInterface
	macs?: PortMac[]
	neighbours?: Neighbour[]
	showMacs: boolean
	open: boolean
	onToggle: () => void
	icons: Record<string, string>
}) {
	const count = macs?.length ?? 0
	const here = macs?.filter((m) => m.here).length ?? 0
	const Chevron = open ? ChevronDownIcon : ChevronRightIcon
	return (
		<>
			<tr
				className={cn("border-b last:border-0 [&>td]:px-2 [&>td]:py-1 [&>td]:whitespace-nowrap", open && "bg-muted/40")}
			>
				<td title={i.a}>
					<span className="me-1.5">
						<CommentButton commentKey={ifCommentKey(device, i.i)} system={system} label={`${deviceName} ${i.n}`} />
					</span>
					{i.n}
					{i.a && i.a !== i.n ? <span className="text-muted-foreground"> {i.a}</span> : null}
					{neighbours && neighbours.length > 0 && (
						<Tooltip>
							<TooltipTrigger asChild>
								<button
									type="button"
									className="ms-2 inline-flex items-center gap-0.5 align-middle text-xs text-muted-foreground hover:text-foreground"
									aria-label={neighbours.map((nb) => nb.name || nb.mac).join(", ")}
								>
									<ArrowLeftRightIcon className="size-3.5" />
									{neighbours.length > 1 && neighbours.length}
								</button>
							</TooltipTrigger>
							<TooltipContent className="max-w-md">
								<div className="space-y-1.5 py-0.5">
									{neighbours.map((nb, k) => (
										<div key={k} className="leading-snug">
											<div className="font-medium">{nb.name || nb.mac}</div>
											<div className="opacity-80">
												{[nb.remPort, nb.addr, nb.proto?.toUpperCase()].filter(Boolean).join(" · ")}
											</div>
											{nb.desc && <div className="opacity-70 whitespace-normal">{nb.desc}</div>}
										</div>
									))}
								</div>
							</TooltipContent>
						</Tooltip>
					)}
				</td>
				<td className={i.o === 1 ? "text-green-600 dark:text-green-500" : i.ad === 2 ? "text-muted-foreground" : ""}>
					{i.ad === 2 ? "admin down" : (operStatus[i.o] ?? (i.o || ""))}
				</td>
				<td>
					{formatSpeed(i.s)}
					{(i.d === 2 || i.d === 3) && <span className="text-muted-foreground ms-1 text-xs">{i.d === 3 ? "FD" : "HD"}</span>}
				</td>
				<td>{formatBps(i.ib)}</td>
				<td>{formatBps(i.ob)}</td>
				<td>{(i.ie || 0) + (i.oe || 0) > 0 ? `${i.ie || 0} / ${i.oe || 0}` : ""}</td>
				{showMacs && (
					<td className="text-end">
						{count > 0 && (
							<button
								type="button"
								onClick={onToggle}
								className="inline-flex items-center gap-0.5 tabular-nums rounded px-1.5 py-0.5 hover:bg-accent"
								title={here === count ? undefined : `${here} placed on this port, ${count - here} behind it`}
							>
								<Chevron className="size-3.5 text-muted-foreground" />
								{count}
							</button>
						)}
					</td>
				)}
			</tr>
			{open && macs && (
				<tr className="border-b">
					<td colSpan={7} className="p-0">
						<PortMacTable macs={macs} icons={icons} />
					</td>
				</tr>
			)}
		</>
	)
}

function PortMacTable({ macs, icons }: { macs: PortMac[]; icons: Record<string, string> }) {
	const [all, setAll] = useState(false)
	const shown = all ? macs : macs.slice(0, 50)
	return (
		<div className="bg-muted/30 px-3 py-2 max-h-96 overflow-y-auto">
			<table className="w-full text-sm">
				<thead>
					<tr className="text-left text-muted-foreground [&>th]:pe-3 [&>th]:py-1 [&>th]:font-normal">
						<th>
							<Trans>Vendor</Trans>
						</th>
						<th>
							<Trans>MAC address</Trans>
						</th>
						<th>IP</th>
						<th>VLAN</th>
						<th>
							<Trans>Where</Trans>
						</th>
					</tr>
				</thead>
				<tbody>
					{shown.map((m) => (
						<tr key={`${m.mac}-${m.vlan}`} className="[&>td]:pe-3 [&>td]:py-1 [&>td]:whitespace-nowrap">
							<td>
								<span className="flex items-center gap-2">
									<VendorIcon vendor={m.vendor} code={m.icon} icons={icons} />
									<span className="max-w-44 truncate">{m.vendor}</span>
								</span>
							</td>
							<td className="font-mono text-[0.8rem]">
								{m.mac}
								{m.infra && (
									<span className="ms-1.5 font-sans text-[0.7rem] px-1.5 py-0.5 rounded bg-muted text-muted-foreground">
										<Trans>polled device</Trans>
									</span>
								)}
							</td>
							<td>{m.ip}</td>
							<td className="tabular-nums">{m.vlan || ""}</td>
							<td className="text-muted-foreground">
								{m.here ? (
									<Trans>on this port</Trans>
								) : m.placedOn ? (
									<Trans>
										behind it, on {m.placedOn} {m.placedPort}
									</Trans>
								) : (
									<Trans>behind it</Trans>
								)}
							</td>
						</tr>
					))}
				</tbody>
			</table>
			{!all && macs.length > shown.length && (
				<button type="button" className="text-xs underline mt-1.5" onClick={() => setAll(true)}>
					<Trans>Show all {macs.length}</Trans>
				</button>
			)}
		</div>
	)
}
