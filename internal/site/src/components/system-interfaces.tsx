import { Trans, useLingui } from "@lingui/react/macro"
import { ChevronDownIcon, ChevronRightIcon, LoaderCircleIcon, RefreshCwIcon, TriangleAlertIcon } from "lucide-react"
import { Fragment, useCallback, useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Switch } from "@/components/ui/switch"
import { pb } from "@/lib/api"
import { cn, formatBytes } from "@/lib/utils"
import type { SystemRecord } from "@/types"

/**
 * The network interfaces of a system's own host, read live by its agent: state, link
 * (ethtool), and for SFP/SFP+/QSFP ports the module and its optical readings
 * (ethtool -m). Fork addition, opened from the system menu.
 */

interface Threshold {
	ha?: number
	hw?: number
	lw?: number
	la?: number
}

interface Module {
	type?: string
	transceiver?: string
	connector?: string
	vendor?: string
	pn?: string
	sn?: string
	rev?: string
	wavelength?: string
	length?: string
	temp?: number
	voltage?: number
	bias?: number
	tx?: number
	rx?: number
	lanes?: { n: number; bias?: number; tx?: number; rx?: number }[]
	thresholds?: Record<string, Threshold>
	status: string
	alarms?: string[]
	fields?: [string, string][]
}

interface HostInterface {
	name: string
	kind: string
	mac?: string
	master?: string
	adminUp: boolean
	oper: string
	link?: boolean
	mtu?: number
	speed?: number
	duplex?: string
	autoneg?: string
	port?: string
	modes?: string
	addrs?: string[]
	driver?: string
	firmware?: string
	bus?: string
	rxBytes?: number
	txBytes?: number
	rxErrors?: number
	txErrors?: number
	rxDropped?: number
	txDropped?: number
	rxCrc?: number
	module?: Module
	moduleError?: string
}

interface Response {
	interfaces: HostInterface[]
	ethtool: boolean
	needNetAdmin?: boolean
	error?: string
	host?: string
}

const shownKinds = new Set(["physical", "wireless", "bond", "bridge", "vlan"])

function speedText(mbps?: number) {
	if (!mbps) return ""
	return mbps >= 1000 ? `${mbps % 1000 ? (mbps / 1000).toFixed(1) : mbps / 1000} Gb/s` : `${mbps} Mb/s`
}

type Level = "ok" | "warning" | "alarm"

function level(v: number | undefined, t?: Threshold): Level | undefined {
	if (v === undefined || !t) return undefined
	if ((t.ha !== undefined && v > t.ha) || (t.la !== undefined && v < t.la)) return "alarm"
	if ((t.hw !== undefined && v > t.hw) || (t.lw !== undefined && v < t.lw)) return "warning"
	return "ok"
}

const levelClass: Record<string, string> = {
	ok: "text-green-600 dark:text-green-500",
	warning: "text-amber-600",
	alarm: "text-red-600 dark:text-red-500",
	"no diagnostics": "text-muted-foreground",
}

function linkState(i: HostInterface): { text: string; cls: string; dot: string } {
	if (!i.adminUp) return { text: "admin down", cls: "text-muted-foreground", dot: "bg-muted-foreground/40" }
	if (i.link === true || i.oper === "up")
		return { text: "up", cls: "text-green-600 dark:text-green-500", dot: "bg-green-500" }
	if (i.oper === "dormant") return { text: "dormant", cls: "text-amber-600", dot: "bg-amber-500" }
	if (i.oper === "unknown" && i.link === undefined)
		return { text: "unknown", cls: "text-muted-foreground", dot: "bg-muted-foreground/40" }
	return { text: "no link", cls: "text-red-600 dark:text-red-500", dot: "bg-red-500" }
}

export function SystemInterfacesSheet({
	system,
	open,
	setOpen,
}: {
	system: SystemRecord
	open: boolean
	setOpen: (o: boolean) => void
}) {
	const { t } = useLingui()
	const [data, setData] = useState<Response | null>(null)
	const [error, setError] = useState("")
	const [loading, setLoading] = useState(false)
	const [showAll, setShowAll] = useState(false)
	const [expanded, setExpanded] = useState<Record<string, boolean>>({})

	const load = useCallback(async () => {
		setLoading(true)
		setError("")
		try {
			const r = await pb.send<Response>("/api/beszel/system-interfaces", { query: { system: system.id } })
			setData(r)
			// open the module panels straight away when there are few
			const withModule = r.interfaces?.filter((i) => i.module) ?? []
			if (withModule.length && withModule.length <= 2) {
				setExpanded(Object.fromEntries(withModule.map((i) => [i.name, true])))
			}
		} catch (e: unknown) {
			setError((e as { message?: string })?.message || String(e))
		} finally {
			setLoading(false)
		}
	}, [system.id])

	useEffect(() => {
		if (open) load()
	}, [open, load])

	const all = data?.interfaces ?? []
	const list = showAll
		? all
		: all.filter((i) => shownKinds.has(i.kind) && !/^(veth|docker|br-|virbr|cni|flannel|cali)/.test(i.name))
	const hidden = all.length - list.length

	return (
		<Sheet open={open} onOpenChange={setOpen}>
			<SheetContent className="w-full sm:max-w-5xl overflow-y-auto p-4 sm:p-6">
				<SheetHeader className="p-0 mb-3">
					<SheetTitle>
						<Trans>Interfaces</Trans> · {system.name}
					</SheetTitle>
					<SheetDescription>
						<Trans>Network interfaces of {data?.host || system.host}, read by its agent with ethtool.</Trans>
					</SheetDescription>
				</SheetHeader>

				<div className="flex items-center gap-3 mb-3">
					<div className="flex items-center gap-2 text-sm">
						<Switch id="show-virtual-ifs" checked={showAll} onCheckedChange={setShowAll} />
						<label htmlFor="show-virtual-ifs">
							<Trans>Show virtual interfaces</Trans>
							{!showAll && hidden > 0 && <span className="text-muted-foreground"> ({hidden})</span>}
						</label>
					</div>
					<Button variant="outline" size="sm" className="ms-auto h-8" onClick={load} disabled={loading}>
						<RefreshCwIcon className={cn("size-4 me-1.5", loading && "animate-spin")} />
						<Trans>Refresh</Trans>
					</Button>
				</div>

				{error && <p className="text-sm text-red-600 dark:text-red-500 mb-3">{error}</p>}
				{data?.error && <p className="text-sm text-muted-foreground mb-3">{data.error}</p>}
				{data && !data.ethtool && !data.error && (
					<Note>
						<Trans>
							ethtool isn't installed on this host, so link details and SFP readings are missing. Install it (zypper in
							ethtool / apt install ethtool) or rerun the agent install command.
						</Trans>
					</Note>
				)}
				{data?.needNetAdmin && (
					<Note>
						<Trans>
							SFP module readings need the CAP_NET_ADMIN capability for the agent. Rerun the agent install command, or
							add CAP_NET_ADMIN to AmbientCapabilities in /etc/systemd/system/songololo-agent.service and restart it.
						</Trans>
					</Note>
				)}

				{!data && !error && <LoaderCircleIcon className="animate-spin size-8 opacity-60 mx-auto my-12" />}

				{data && list.length > 0 && (
					<div className="overflow-x-auto border rounded-md">
						<table className="w-full text-sm">
							<thead>
								<tr className="border-b text-left [&>th]:px-2.5 [&>th]:py-2 [&>th]:font-medium [&>th]:text-muted-foreground [&>th]:whitespace-nowrap">
									<th>
										<Trans>Interface</Trans>
									</th>
									<th>
										<Trans>Link</Trans>
									</th>
									<th>
										<Trans>Speed</Trans>
									</th>
									<th>
										<Trans>Port</Trans>
									</th>
									<th>
										<Trans>Module</Trans>
									</th>
									<th>
										<Trans>Addresses</Trans>
									</th>
									<th>
										<Trans>Driver</Trans>
									</th>
									<th className="text-end!">RX / TX</th>
									<th className="text-end!">
										<Trans>Errors</Trans>
									</th>
								</tr>
							</thead>
							<tbody>
								{list.map((i) => {
									const st = linkState(i)
									const isOpen = !!expanded[i.name]
									const canOpen = !!i.module || !!i.moduleError || !!i.modes || !!i.firmware
									const Chevron = isOpen ? ChevronDownIcon : ChevronRightIcon
									const errs = (i.rxErrors ?? 0) + (i.txErrors ?? 0)
									return (
										<Fragment key={i.name}>
											<tr
												className={cn(
													"border-b last:border-0 [&>td]:px-2.5 [&>td]:py-2 align-top",
													canOpen && "cursor-pointer hover:bg-muted/40",
													isOpen && "bg-muted/40"
												)}
												onClick={() => canOpen && setExpanded({ ...expanded, [i.name]: !isOpen })}
											>
												<td className="whitespace-nowrap">
													<div className="flex items-center gap-2">
														{canOpen ? (
															<Chevron className="size-3.5 text-muted-foreground" />
														) : (
															<span className="w-3.5" />
														)}
														<span className={cn("size-2 rounded-full shrink-0", st.dot)} />
														<span className="font-medium">{i.name}</span>
													</div>
													<div className="ps-9 text-xs text-muted-foreground">
														{i.kind}
														{i.master && <> · in {i.master}</>}
														{i.mtu ? <> · MTU {i.mtu}</> : null}
													</div>
												</td>
												<td className={cn("whitespace-nowrap", st.cls)}>{st.text}</td>
												<td className="whitespace-nowrap">
													{speedText(i.speed)}
													{i.duplex && i.speed ? <span className="text-muted-foreground"> {i.duplex}</span> : null}
												</td>
												<td className="whitespace-nowrap text-muted-foreground">{i.port}</td>
												<td className="whitespace-nowrap">
													<ModuleSummary i={i} />
												</td>
												<td className="font-mono text-[0.78rem]">
													{i.addrs?.map((a) => (
														<div key={a}>{a}</div>
													))}
													{i.mac && <div className="text-muted-foreground">{i.mac}</div>}
												</td>
												<td className="whitespace-nowrap text-muted-foreground">{i.driver}</td>
												<td className="whitespace-nowrap text-end tabular-nums text-muted-foreground">
													{formatTraffic(i.rxBytes)} / {formatTraffic(i.txBytes)}
												</td>
												<td
													className={cn(
														"whitespace-nowrap text-end tabular-nums",
														errs + (i.rxCrc ?? 0) > 0 && "text-amber-600"
													)}
													title={`rx errors ${i.rxErrors ?? 0}, tx errors ${i.txErrors ?? 0}, CRC ${i.rxCrc ?? 0}, rx dropped ${i.rxDropped ?? 0}, tx dropped ${i.txDropped ?? 0}`}
												>
													{errs > 0 || i.rxCrc ? `${errs}${i.rxCrc ? ` (CRC ${i.rxCrc})` : ""}` : ""}
												</td>
											</tr>
											{isOpen && (
												<tr className="border-b last:border-0">
													<td colSpan={9} className="p-0">
														<InterfaceDetail i={i} />
													</td>
												</tr>
											)}
										</Fragment>
									)
								})}
							</tbody>
						</table>
					</div>
				)}
				{data && list.length === 0 && !data.error && (
					<p className="text-sm text-muted-foreground">
						<Trans>No interfaces to show.</Trans>
					</p>
				)}
				<p className="text-xs text-muted-foreground mt-3">
					{t`Optical power in dBm; thresholds are the module's own. Counters are totals since the interface came up.`}
				</p>
			</SheetContent>
		</Sheet>
	)
}

function formatTraffic(b?: number) {
	if (!b) return "0"
	const { value, unit } = formatBytes(b, false, undefined, false)
	return `${value >= 100 ? Math.round(value) : value.toFixed(1)} ${unit}`
}

function Note({ children }: { children: React.ReactNode }) {
	return (
		<div className="flex gap-2 text-sm rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 mb-3">
			<TriangleAlertIcon className="size-4 text-amber-600 shrink-0 mt-0.5" />
			<div>{children}</div>
		</div>
	)
}

function ModuleSummary({ i }: { i: HostInterface }) {
	const m = i.module
	if (!m) {
		return i.moduleError ? <span className="text-amber-600 text-xs">no access</span> : null
	}
	return (
		<span className="inline-flex items-center gap-1.5">
			<span
				className={cn(
					"size-2 rounded-full",
					m.status === "ok"
						? "bg-green-500"
						: m.status === "warning"
							? "bg-amber-500"
							: m.status === "alarm"
								? "bg-red-500"
								: "bg-muted-foreground/40"
				)}
			/>
			<span>{m.type}</span>
			{m.rx !== undefined && (
				<span className={cn("tabular-nums", levelClass[level(m.rx, m.thresholds?.rx) ?? "ok"])}>
					RX {m.rx.toFixed(1)}
				</span>
			)}
			{m.rx === undefined && m.lanes?.length ? (
				<span className="text-muted-foreground">{m.lanes.length} lanes</span>
			) : null}
		</span>
	)
}

function InterfaceDetail({ i }: { i: HostInterface }) {
	const m = i.module
	const [showFields, setShowFields] = useState(false)
	return (
		<div className="bg-muted/30 px-4 py-3 grid gap-4 text-sm">
			<dl className="grid grid-cols-[auto_1fr] sm:grid-cols-[auto_1fr_auto_1fr] gap-x-5 gap-y-1">
				{(
					[
						["Auto-negotiation", i.autoneg],
						["Firmware", i.firmware],
						["Bus", i.bus],
						["Link modes", i.modes],
					] as const
				)
					.filter(([, v]) => v)
					.map(([k, v]) => (
						<Fragment key={k}>
							<dt className="text-muted-foreground">{k}</dt>
							<dd className="break-words">{v}</dd>
						</Fragment>
					))}
			</dl>
			{i.moduleError && <p className="text-amber-600">{i.moduleError}</p>}
			{m && (
				<>
					<div>
						<h4 className="font-medium mb-1.5 flex items-center gap-2">
							<Trans>Module</Trans>
							<span className={cn("text-xs font-normal", levelClass[m.status])}>{m.status}</span>
						</h4>
						<dl className="grid grid-cols-[auto_1fr] sm:grid-cols-[auto_1fr_auto_1fr] gap-x-5 gap-y-1">
							{(
								[
									["Type", [m.type, m.transceiver].filter(Boolean).join(" · ")],
									["Connector", m.connector],
									["Vendor", m.vendor],
									["Part number", [m.pn, m.rev && `rev ${m.rev}`].filter(Boolean).join(" ")],
									["Serial", m.sn],
									["Wavelength", m.wavelength],
									["Length", m.length],
								] as const
							)
								.filter(([, v]) => v)
								.map(([k, v]) => (
									<Fragment key={k}>
										<dt className="text-muted-foreground">{k}</dt>
										<dd>{v}</dd>
									</Fragment>
								))}
						</dl>
					</div>
					{m.status !== "no diagnostics" && (
						<div>
							<h4 className="font-medium mb-1.5">
								<Trans>Diagnostics</Trans>
							</h4>
							<div className="overflow-x-auto">
								<table className="text-sm">
									<thead>
										<tr className="text-left text-muted-foreground [&>th]:pe-6 [&>th]:py-1 [&>th]:font-normal">
											<th />
											<th>
												<Trans>Now</Trans>
											</th>
											<th>
												<Trans>Low alarm</Trans>
											</th>
											<th>
												<Trans>Low warning</Trans>
											</th>
											<th>
												<Trans>High warning</Trans>
											</th>
											<th>
												<Trans>High alarm</Trans>
											</th>
										</tr>
									</thead>
									<tbody className="tabular-nums">
										<Reading label="RX power" unit="dBm" v={m.rx} t={m.thresholds?.rx} />
										<Reading label="TX power" unit="dBm" v={m.tx} t={m.thresholds?.tx} />
										<Reading label="Laser bias" unit="mA" v={m.bias} t={m.thresholds?.bias} />
										<Reading label="Temperature" unit="°C" v={m.temp} t={m.thresholds?.temp} />
										<Reading label="Voltage" unit="V" v={m.voltage} t={m.thresholds?.voltage} digits={2} />
									</tbody>
								</table>
							</div>
							{!!m.lanes?.length && (
								<table className="text-sm mt-3">
									<thead>
										<tr className="text-left text-muted-foreground [&>th]:pe-6 [&>th]:py-1 [&>th]:font-normal">
											<th>
												<Trans>Lane</Trans>
											</th>
											<th>RX dBm</th>
											<th>TX dBm</th>
											<th>
												<Trans>Bias</Trans> mA
											</th>
										</tr>
									</thead>
									<tbody className="tabular-nums">
										{m.lanes.map((l) => (
											<tr key={l.n} className="[&>td]:pe-6 [&>td]:py-0.5">
												<td>{l.n}</td>
												<td className={levelClass[level(l.rx, m.thresholds?.rx) ?? "ok"]}>{fmt(l.rx)}</td>
												<td className={levelClass[level(l.tx, m.thresholds?.tx) ?? "ok"]}>{fmt(l.tx)}</td>
												<td>{fmt(l.bias)}</td>
											</tr>
										))}
									</tbody>
								</table>
							)}
							{!!m.alarms?.length && <p className="text-amber-600 mt-2">{m.alarms.join(", ")}</p>}
						</div>
					)}
					{!!m.fields?.length && (
						<div>
							<button type="button" className="text-xs underline" onClick={() => setShowFields(!showFields)}>
								{showFields ? <Trans>Hide all module data</Trans> : <Trans>All module data ({m.fields.length})</Trans>}
							</button>
							{showFields && (
								<dl className="grid grid-cols-[auto_1fr] gap-x-5 gap-y-0.5 mt-2 text-xs font-mono">
									{m.fields.map(([k, v], n) => (
										<Fragment key={n}>
											<dt className="text-muted-foreground">{k}</dt>
											<dd className="break-all">{v}</dd>
										</Fragment>
									))}
								</dl>
							)}
						</div>
					)}
				</>
			)}
		</div>
	)
}

function fmt(v?: number, digits = 2) {
	if (v === undefined) return ""
	if (v <= -40) return "no light"
	return v.toFixed(digits)
}

function Reading({
	label,
	unit,
	v,
	t,
	digits = 2,
}: {
	label: string
	unit: string
	v?: number
	t?: Threshold
	digits?: number
}) {
	if (v === undefined) return null
	const lv = level(v, t)
	return (
		<tr className="[&>td]:pe-6 [&>td]:py-0.5">
			<td className="text-muted-foreground">{label}</td>
			<td className={cn("font-medium", lv && levelClass[lv])}>
				{fmt(v, digits)} {v > -40 && unit}
			</td>
			<td>{fmt(t?.la, digits)}</td>
			<td>{fmt(t?.lw, digits)}</td>
			<td>{fmt(t?.hw, digits)}</td>
			<td>{fmt(t?.ha, digits)}</td>
		</tr>
	)
}
