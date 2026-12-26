import { Trans, useLingui } from "@lingui/react/macro"
import {
	ActivityIcon,
	ChevronDownIcon,
	ChevronRightIcon,
	CircleAlertIcon,
	FileTextIcon,
	OctagonAlertIcon,
	LoaderCircleIcon,
	RadarIcon,
	RefreshCwIcon,
	SquareIcon,
	TriangleAlertIcon,
} from "lucide-react"
import { memo, useCallback, useEffect, useMemo, useState } from "react"
import { FeatureGate, FeatureSwitch } from "@/components/feature-switch"
import { CommentButton } from "@/components/comment-button"
import { nodeCommentKey } from "@/lib/comments"
import { FooterRepoLink } from "@/components/footer-repo-link"
import { NodeScan } from "@/components/nodes/node-scan"
import { PortReport, type ReportKind } from "@/components/nodes/port-report"
import { VendorIcon, useVendorIcons } from "@/components/nodes/vendor-icon"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { TableFilterInput } from "@/components/ui/data-table-settings"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { isReadOnlyUser, pb } from "@/lib/api"
import { useToast } from "@/components/ui/use-toast"
import { cn, formatNumber, formatRelativeTime, secondsToString } from "@/lib/utils"
import type { NetworkNodeRecord } from "@/types"

/**
 * Nodes app: every MAC address the polled switches and routers know, grouped by
 * vendor, with its IP addresses and the switch port it's on (fork addition).
 */

const ranges = { "1d": 86400e3, "7d": 7 * 86400e3, "30d": 30 * 86400e3, all: 0 } as const
type Range = keyof typeof ranges

/** rows shown per vendor before "show all" */
const groupRowLimit = 100

/** a node's last security scan, as the table needs it */
interface ScanSummary {
	mac: string
	vulns: number
	max_cvss: number
	open_ports: number
	scanned: number
	failed: boolean
	checked: boolean
}

/** the scan of all nodes, from the hub */
interface ScanBatch {
	running: boolean
	trigger?: string
	by?: string
	started?: number
	finished?: number
	total: number
	done: number
	failed: number
	skipped: number
	vulnerable: number
	current: string[]
	cancelled?: boolean
	notes?: string[]
}

function ago(ms: number) {
	return ms ? formatRelativeTime(Math.max(0, Math.round((Date.now() - ms) / 1000))) : ""
}

function matches(n: NetworkNodeRecord, q: string) {
	if (!q) return true
	const hay = [
		n.mac,
		n.mac.replace(/:/g, ""),
		n.mac.replace(/:/g, "-"),
		n.vendor,
		n.org,
		n.device_name,
		n.port,
		n.via,
		n.vlan ? `vlan ${n.vlan}` : "",
	]
	for (const ip of n.ips ?? []) hay.push(ip.ip)
	return hay.some((h) => h?.toLowerCase().includes(q))
}

const Page = memo(() => {
	const { t } = useLingui()
	const icons = useVendorIcons()
	const [nodes, setNodes] = useState<NetworkNodeRecord[] | null>(null)
	const [loading, setLoading] = useState(false)
	const [range, setRange] = useState<Range>("7d")
	const [filter, setFilter] = useState("")
	const [vendor, setVendor] = useState("")
	const [noIpOnly, setNoIpOnly] = useState(false)
	const [open, setOpen] = useState<Record<string, boolean>>({})
	const [showAll, setShowAll] = useState<Record<string, boolean>>({})
	const [selected, setSelected] = useState<NetworkNodeRecord | null>(null)
	const [scans, setScans] = useState<Record<string, ScanSummary>>({})
	const [batch, setBatch] = useState<ScanBatch | null>(null)
	const [batchError, setBatchError] = useState("")
	const readOnly = isReadOnlyUser()
	const [report, setReport] = useState<ReportKind | null>(null)

	const loadScans = useCallback(async () => {
		try {
			const list = await pb.collection<ScanSummary>("node_scans").getFullList({
				fields: "mac,vulns,max_cvss,open_ports,scanned,failed,checked",
				batch: 1000,
			})
			setScans(Object.fromEntries(list.map((x) => [x.mac, x])))
		} catch {
			// keep what we have
		}
	}, [])

	// the scan of all nodes: read on open, then every few seconds while it runs
	useEffect(() => {
		let stop = false
		let timer: ReturnType<typeof setTimeout>
		const poll = async () => {
			try {
				const b = await pb.send<ScanBatch>("/api/beszel/nodes/scan-all", {})
				if (stop) return
				setBatch((prev) => {
					// refresh the dots as scans finish
					if (!prev || prev.done + prev.failed !== b.done + b.failed || prev.running !== b.running) loadScans()
					return b
				})
				timer = setTimeout(poll, b.running ? 4000 : 30000)
			} catch {
				if (!stop) timer = setTimeout(poll, 30000)
			}
		}
		poll()
		return () => {
			stop = true
			clearTimeout(timer)
		}
	}, [loadScans])

	const scanAll = async (on: boolean) => {
		setBatchError("")
		try {
			const b = await pb.send<ScanBatch>("/api/beszel/nodes/scan-all", { method: on ? "POST" : "DELETE" })
			setBatch(b)
		} catch (e) {
			const x = e as { response?: { message?: string }; message?: string }
			setBatchError(x?.response?.message || x?.message || String(e))
		}
	}

	useEffect(() => {
		document.title = `${t`Nodes`} / Songololo`
	}, [t])

	const load = useCallback(async () => {
		setLoading(true)
		try {
			const span = ranges[range]
			const list = await pb.collection<NetworkNodeRecord>("network_nodes").getFullList({
				sort: "vendor,mac",
				filter: span ? pb.filter("last_seen >= {:since}", { since: Date.now() - span }) : "",
				batch: 1000,
			})
			setNodes(list)
			loadScans()
		} catch {
			setNodes((n) => n ?? [])
		} finally {
			setLoading(false)
		}
	}, [range, loadScans])

	useEffect(() => {
		load()
		const id = setInterval(load, 60_000)
		return () => clearInterval(id)
	}, [load])

	const q = filter.trim().toLowerCase()
	// base = search applied; filtered also applies the "no IP only" toggle
	const base = useMemo(() => (nodes ?? []).filter((n) => matches(n, q)), [nodes, q])
	const filtered = useMemo(() => (noIpOnly ? base.filter((n) => !n.ip) : base), [base, noIpOnly])

	// vendors by number of MACs, with the search applied but not the vendor pick
	const vendors = useMemo(() => {
		const m = new Map<string, number>()
		for (const n of filtered) m.set(n.vendor || "Unknown", (m.get(n.vendor || "Unknown") ?? 0) + 1)
		return [...m.entries()].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
	}, [filtered])
	// icon code per vendor, from its nodes
	const codes = useMemo(() => {
		const m: Record<string, string> = {}
		for (const n of nodes ?? []) if (n.icon && !m[n.vendor]) m[n.vendor] = n.icon
		return m
	}, [nodes])

	const groups = useMemo(() => {
		const m = new Map<string, NetworkNodeRecord[]>()
		for (const n of filtered) {
			const v = n.vendor || "Unknown"
			if (vendor && v !== vendor) continue
			const list = m.get(v) ?? []
			list.push(n)
			m.set(v, list)
		}
		return vendors.filter(([v]) => m.has(v)).map(([v]) => [v, m.get(v) ?? []] as const)
	}, [filtered, vendors, vendor])

	const total = filtered.length
	const withIp = useMemo(() => filtered.filter((n) => n.ip).length, [filtered])
	// full no-IP count (independent of the toggle), for the clickable filter
	const noIpCount = useMemo(() => base.filter((n) => !n.ip).length, [base])
	const vulnerableCount = useMemo(() => filtered.filter((n) => scans[n.mac]?.vulns).length, [filtered, scans])
	const scanning = useMemo(() => new Set(batch?.running ? batch.current : []), [batch])
	// small lists open every group; big ones only when searching or one vendor is picked
	const defaultOpen = total <= 300 || !!q || !!vendor
	const [chipsAll, setChipsAll] = useState(false)
	const chips = chipsAll ? vendors : vendors.slice(0, 14)

	return (
		<>
			<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="p-0 mb-4">
					<div className="grid md:flex gap-x-5 gap-y-3 w-full items-end">
						<div className="px-2 sm:px-1">
							<CardTitle className="mb-2 flex items-center gap-3">
								<Trans>Nodes</Trans>
								<FeatureSwitch name="nodes" />
							</CardTitle>
							<CardDescription>
								<Trans>
									MAC addresses in the MAC and ARP tables of your switches and routers, and in your agent hosts'
									neighbour tables, with their IP and switch port. Refreshed every 10 minutes.
								</Trans>
							</CardDescription>
						</div>
						<div className="flex flex-wrap gap-2 ms-auto w-full md:w-auto">
							{batch?.running ? (
								<Button
									variant="outline"
									className="h-9"
									disabled={readOnly || batch.cancelled}
									onClick={() => scanAll(false)}
									title={t`Stop after the scans already running`}
								>
									<LoaderCircleIcon className="size-4 me-1.5 animate-spin" />
									{batch.cancelled ? (
										<Trans>Stopping…</Trans>
									) : (
										<Trans>
											Scanning {formatNumber(batch.done + batch.failed)} of {formatNumber(batch.total - batch.skipped)}
										</Trans>
									)}
									{!batch.cancelled && <SquareIcon className="size-3 ms-2 fill-current opacity-70" />}
								</Button>
							) : (
								<Button
									variant="outline"
									className="h-9"
									disabled={readOnly || !nodes?.length}
									onClick={() => scanAll(true)}
									title={readOnly ? t`Read-only users can't start scans` : t`Scan every node with an IP address now`}
								>
									<RadarIcon className="size-4 me-1.5" />
									<Trans>Scan all now</Trans>
								</Button>
							)}
							<Button
								variant="outline"
								className="h-9"
								onClick={() => setReport("errors")}
								title={t`The 40 node ports with the most errors`}
							>
								<OctagonAlertIcon className="size-4 me-1.5" />
								<Trans>Top errors</Trans>
							</Button>
							<Button
								variant="outline"
								className="h-9"
								onClick={() => setReport("traffic")}
								title={t`The 40 node ports with the most traffic`}
							>
								<ActivityIcon className="size-4 me-1.5" />
								<Trans>Top traffic</Trans>
							</Button>
							<TableFilterInput value={filter} onChange={setFilter} />
							<Select value={range} onValueChange={(v) => setRange(v as Range)}>
								<SelectTrigger className="w-40 h-9">
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									<SelectItem value="1d">{t`Seen in 24 hours`}</SelectItem>
									<SelectItem value="7d">{t`Seen in 7 days`}</SelectItem>
									<SelectItem value="30d">{t`Seen in 30 days`}</SelectItem>
									<SelectItem value="all">{t`All`}</SelectItem>
								</SelectContent>
							</Select>
							<Button variant="outline" size="icon" className="size-9" onClick={load} aria-label={t`Refresh`}>
								<RefreshCwIcon className={cn("size-4", loading && "animate-spin")} />
							</Button>
						</div>
					</div>
				</CardHeader>

				{nodes === null ? (
					<LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto my-16" />
				) : nodes.length === 0 ? (
					<p className="text-sm text-muted-foreground px-2 py-10 text-center max-w-xl mx-auto">
						<Trans>
							No MAC addresses yet. Switches and routers added as SNMP devices report their MAC and ARP tables every 5
							minutes; this fills in after the next report. The agents need this Songololo version.
						</Trans>
					</p>
				) : (
					<>
						<div className="text-sm text-muted-foreground px-1 mb-3">
							{formatNumber(total)} <Trans>MAC addresses</Trans> · {formatNumber(vendors.length)} <Trans>vendors</Trans>{" "}
							· {formatNumber(withIp)} <Trans>with an IP address</Trans>
							{noIpCount > 0 && (
								<>
									{" · "}
									<button
										type="button"
										onClick={() => setNoIpOnly((v) => !v)}
										className={cn(
											"underline-offset-2 hover:underline",
											noIpOnly && "text-primary font-medium"
										)}
									>
										<Trans>{formatNumber(noIpCount)} without</Trans>
									</button>
								</>
							)}
							{vulnerableCount > 0 && (
								<>
									{" · "}
									<span className="text-red-600 dark:text-red-400">
										<Trans>{formatNumber(vulnerableCount)} with known vulnerabilities</Trans>
									</span>
									<VulnReportButton nodes={groups.flatMap(([, list]) => list)} filter={[vendor, filter.trim()].filter(Boolean).join(", ")} />
								</>
							)}
							{batch && !batch.running && batch.finished ? (
								<span className="block sm:inline">
									{" · "}
									<Trans>
										Last scan of all nodes {new Date(batch.finished).toLocaleString()}: {formatNumber(batch.done)}{" "}
										scanned
									</Trans>
									{batch.failed > 0 && <>, {t`${formatNumber(batch.failed)} failed`}</>}
									{batch.skipped > 0 && <>, {t`${formatNumber(batch.skipped)} skipped`}</>}
									{batch.cancelled && <>, {t`stopped`}</>}
								</span>
							) : null}
						</div>
						{batchError && (
							<p className="text-sm text-red-600 dark:text-red-400 px-1 mb-3 flex items-center gap-1.5">
								<TriangleAlertIcon className="size-4" />
								{batchError}
							</p>
						)}
						{batch?.notes?.map((n) => (
							<p key={n} className="text-xs text-muted-foreground px-1 mb-1">
								{n}
							</p>
						))}
						<div className="flex flex-wrap gap-1.5 mb-4">
							<Chip active={!vendor} onClick={() => setVendor("")}>
								<Trans>All</Trans>
								<span className="text-muted-foreground tabular-nums">{formatNumber(total)}</span>
							</Chip>
							{chips.map(([v, c]) => (
								<Chip key={v} active={vendor === v} onClick={() => setVendor(vendor === v ? "" : v)}>
									<VendorIcon vendor={v} code={codes[v]} icons={icons} className="size-4" />
									<span className="max-w-40 truncate">{v}</span>
									<span className="text-muted-foreground tabular-nums">{formatNumber(c)}</span>
								</Chip>
							))}
							{vendors.length > 14 && (
								<Chip active={false} onClick={() => setChipsAll(!chipsAll)}>
									{chipsAll ? <Trans>Fewer</Trans> : <Trans>{vendors.length - 14} more</Trans>}
								</Chip>
							)}
						</div>

						<div className="max-w-full overflow-auto border rounded-md">
							<table className="text-sm w-full text-nowrap">
								<thead className="border-b-2 text-muted-foreground">
									<tr className="[&>th]:px-3 [&>th]:py-2.5 [&>th]:font-medium [&>th]:text-start">
										<th>
											<Trans>MAC address</Trans>
										</th>
										<th>
											<Trans>IP address</Trans>
										</th>
										<th className="text-center! px-1!" title={t`Security scan`}>
											<Trans>Scan</Trans>
										</th>
										<th>
											<Trans>Switch / router</Trans>
										</th>
										<th>
											<Trans>Port</Trans>
										</th>
										<th>VLAN</th>
										<th className="text-end!">
											<Trans>MACs on port</Trans>
										</th>
										<th>
											<Trans>Last seen</Trans>
										</th>
										<th>
											<Trans>Seen for</Trans>
										</th>
									</tr>
								</thead>
								<tbody>
									{groups.length === 0 && (
										<tr>
											<td colSpan={9} className="h-24 text-center text-muted-foreground">
												<Trans>No results.</Trans>
											</td>
										</tr>
									)}
									{groups.map(([v, list]) => {
										const isOpen = open[v] ?? defaultOpen
										const rows = showAll[v] ? list : list.slice(0, groupRowLimit)
										return (
											<GroupRows
												key={v}
												vendor={v}
												code={codes[v]}
												list={list}
												rows={isOpen ? rows : []}
												open={isOpen}
												icons={icons}
												onToggle={() => setOpen({ ...open, [v]: !isOpen })}
												onShowAll={
													list.length > rows.length && isOpen ? () => setShowAll({ ...showAll, [v]: true }) : undefined
												}
												onSelect={setSelected}
												scans={scans}
												scanning={scanning}
											/>
										)
									})}
								</tbody>
							</table>
						</div>
					</>
				)}
			</Card>
			<NodeSheet node={selected} icons={icons} onClose={() => setSelected(null)} onScanned={loadScans} />
			{report && (
				<PortReport
					kind={report}
					open={!!report}
					setOpen={(o) => !o && setReport(null)}
					icons={icons}
					onSelectNode={(id) => {
						const n = nodes?.find((x) => x.id === id)
						if (n) {
							setReport(null)
							setSelected(n)
						}
					}}
				/>
			)}
			<FooterRepoLink />
		</>
	)
})

function Chip({ active, onClick, children }: { active: boolean; onClick: () => void; children: React.ReactNode }) {
	return (
		<button
			type="button"
			onClick={onClick}
			className={cn(
				"flex items-center gap-1.5 h-7 px-2.5 rounded-md border text-xs transition-colors",
				active ? "bg-accent border-foreground/30" : "hover:bg-accent/60"
			)}
		>
			{children}
		</button>
	)
}

/** a node with addresses, none of them IPv4; the hub picks an IPv4 address whenever it has one */
const ipv6Only = (n: NetworkNodeRecord) => !!n.ip?.includes(":")
const IPV6_ONLY = "text-amber-600 dark:text-amber-400"

/** how long a node has been around: from when it was first seen to when it was last seen */
function seenFor(n: NetworkNodeRecord) {
	if (!n.first_seen) return ""
	const s = Math.max(0, (n.last_seen || Date.now()) - n.first_seen) / 1000
	return secondsToString(s, s >= 86400 ? "day" : s >= 3600 ? "hour" : "minute")
}

/** creates the PDF report of the listed nodes' vulnerabilities (fork addition) */
function VulnReportButton({ nodes, filter }: { nodes: NetworkNodeRecord[]; filter: string }) {
	const { t } = useLingui()
	const { toast } = useToast()
	const [busy, setBusy] = useState("")
	const run = async () => {
		setBusy("...")
		try {
			const { generateVulnReport } = await import("@/lib/vuln-report")
			const warning = await generateVulnReport(nodes, setBusy, filter)
			if (warning) toast({ title: t`Report created without some descriptions`, description: warning })
		} catch (e) {
			toast({ title: t`The report could not be created`, description: (e as Error)?.message, variant: "destructive" })
		} finally {
			setBusy("")
		}
	}
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<button
					type="button"
					onClick={run}
					disabled={!!busy}
					className="ms-2 inline-flex items-center gap-1 align-text-bottom rounded border px-1.5 py-0.5 text-xs text-foreground hover:bg-accent disabled:opacity-60"
				>
					{busy ? <LoaderCircleIcon className="size-3.5 animate-spin" /> : <FileTextIcon className="size-3.5" />}
					{busy ? <span className="tabular-nums">{busy}</span> : <Trans>Report</Trans>}
				</button>
			</TooltipTrigger>
			<TooltipContent>
				<Trans>Download a PDF: what the internet sees of the agents, and the top vulnerabilities per node, with mitigations</Trans>
			</TooltipContent>
		</Tooltip>
	)
}

/** red exclamation: known vulnerabilities; green dot: scanned, none known; grey: failed */
function ScanMark({ scan, running }: { scan?: ScanSummary; running: boolean }) {
	const { t } = useLingui()
	if (running) {
		return <LoaderCircleIcon className="size-3.5 animate-spin text-muted-foreground inline-block" aria-label={t`Scanning`} />
	}
	if (!scan?.scanned) return null
	const when = new Date(scan.scanned).toLocaleString()
	let mark: React.ReactNode
	let text: string
	if (scan.vulns > 0) {
		mark = <CircleAlertIcon className="size-4 text-red-600 dark:text-red-500 inline-block" />
		text = t`${scan.vulns} known vulnerabilities, highest CVSS ${scan.max_cvss.toFixed(1)} · scanned ${when}`
	} else if (scan.failed) {
		mark = <span className="inline-block size-2.5 rounded-full border-2 border-muted-foreground/60" />
		text = t`No result at the last scan: the node didn't reply, or the scan failed · ${when}`
	} else {
		mark = <span className="inline-block size-2.5 rounded-full bg-green-500" />
		text = scan.checked
			? t`Scanned ${when}: no known vulnerabilities, ${scan.open_ports} open ports`
			: t`Scanned ${when}: ${scan.open_ports} open ports, vulnerabilities not checked`
	}
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<span className="inline-flex items-center justify-center size-5 align-middle" role="img" aria-label={text}>
					{mark}
				</span>
			</TooltipTrigger>
			<TooltipContent>{text}</TooltipContent>
		</Tooltip>
	)
}

function GroupRows({
	vendor,
	code,
	list,
	rows,
	open,
	icons,
	onToggle,
	onShowAll,
	onSelect,
	scans,
	scanning,
}: {
	vendor: string
	code?: string
	list: NetworkNodeRecord[]
	rows: NetworkNodeRecord[]
	open: boolean
	icons: Record<string, string>
	onToggle: () => void
	onShowAll?: () => void
	onSelect: (n: NetworkNodeRecord) => void
	scans: Record<string, ScanSummary>
	scanning: Set<string>
}) {
	const { t } = useLingui()
	const Chevron = open ? ChevronDownIcon : ChevronRightIcon
	return (
		<>
			<tr className="bg-muted/40 border-b cursor-pointer hover:bg-muted/70" onClick={onToggle}>
				<td colSpan={9} className="px-3 py-2">
					<div className="flex items-center gap-2 font-medium">
						<Chevron className="size-4 text-muted-foreground" />
						<span className="w-16 flex">
							<VendorIcon vendor={vendor} code={code} icons={icons} />
						</span>
						<span>{vendor}</span>
						<span className="text-muted-foreground font-normal tabular-nums">{formatNumber(list.length)}</span>
					</div>
				</td>
			</tr>
			{rows.map((n) => (
				<tr
					key={n.id}
					className="border-b last:border-b-0 hover:bg-muted/30 cursor-pointer [&>td]:px-3 [&>td]:py-2"
					onClick={() => onSelect(n)}
				>
					<td className="font-mono text-[0.8rem]">
						<span className={cn("ps-6", ipv6Only(n) && IPV6_ONLY)}>{n.mac}</span>
						<span className="ms-1.5">
							<CommentButton commentKey={nodeCommentKey(n.mac)} system={n.system} label={n.mac} />
						</span>
						{n.infra && (
							<span className="ms-2 text-[0.7rem] font-sans px-1.5 py-0.5 rounded bg-muted text-muted-foreground">
								<Trans>polled device</Trans>
							</span>
						)}
					</td>
					<td>
						{ipv6Only(n) ? (
							<span className={IPV6_ONLY} title={t`Only an IPv6 address is known: no ARP table read has an IPv4 address for it`}>
								{n.ip}
							</span>
						) : (
							n.ip
						)}
						{(n.ips?.length ?? 0) > 1 && <span className="text-muted-foreground"> +{(n.ips?.length ?? 1) - 1}</span>}
					</td>
					<td className="px-1! text-center">
						<ScanMark scan={scans[n.mac]} running={scanning.has(n.mac)} />
					</td>
					<td>{n.device_name}</td>
					<td>
						<span className="inline-flex items-center gap-1.5">
							{n.port}
							{n.uplink && (
								<Tooltip>
									<TooltipTrigger asChild>
										<TriangleAlertIcon className="size-3.5 text-amber-600" />
									</TooltipTrigger>
									<TooltipContent>
										<Trans>Only seen on uplinks; it is somewhere behind {n.via || "this port"}</Trans>
									</TooltipContent>
								</Tooltip>
							)}
							{n.via === "ARP only" && <span className="text-muted-foreground text-xs">(ARP)</span>}
							{n.via === "wireless" && <span className="text-muted-foreground text-xs">(wireless)</span>}
						</span>
					</td>
					<td className="tabular-nums">{n.vlan || ""}</td>
					<td className="tabular-nums text-end">{n.port_macs || ""}</td>
					<td>{ago(n.last_seen)}</td>
					<td
						className="text-muted-foreground whitespace-nowrap"
						title={n.first_seen ? t`First seen ${new Date(n.first_seen).toLocaleString()}` : undefined}
					>
						{seenFor(n)}
					</td>
				</tr>
			))}
			{onShowAll && (
				<tr className="border-b">
					<td colSpan={9} className="px-3 py-1.5">
						<Button variant="ghost" size="sm" className="ms-6 h-7" onClick={onShowAll}>
							<Trans>Show all {formatNumber(list.length)}</Trans>
						</Button>
					</td>
				</tr>
			)}
		</>
	)
}

function NodeSheet({
	node,
	icons,
	onClose,
	onScanned,
}: {
	node: NetworkNodeRecord | null
	icons: Record<string, string>
	onClose: () => void
	onScanned?: () => void
}) {
	const { t } = useLingui()
	return (
		<Sheet open={!!node} onOpenChange={(o) => !o && onClose()}>
			<SheetContent className="w-full sm:max-w-xl overflow-y-auto p-4 sm:p-6">
				{node && (
					<>
						<SheetHeader className="mb-4 p-0">
							<SheetTitle className="flex items-center gap-2 font-mono">
								<VendorIcon vendor={node.vendor} code={node.icon} icons={icons} className="size-6" />
								{node.mac}
							</SheetTitle>
							<SheetDescription>
								{node.vendor}
								{node.org && node.org !== node.vendor && ` · ${node.org}`}
							</SheetDescription>
						</SheetHeader>
						<dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 text-sm mb-6">
							{(
								[
									[t`Switch / router`, node.device_name],
									[t`Port`, node.port + (node.vlan ? ` · VLAN ${node.vlan}` : "")],
									[t`MACs on port`, node.port_macs ? String(node.port_macs) : ""],
									[t`Uplink`, node.uplink ? t`Only seen on uplinks, behind ${node.via}` : ""],
									[
										t`Last seen`,
										node.last_seen ? `${ago(node.last_seen)} (${new Date(node.last_seen).toLocaleString()})` : "",
									],
									[t`First seen`, node.first_seen ? new Date(node.first_seen).toLocaleString() : ""],
									[t`Moved`, node.moved ? new Date(node.moved).toLocaleString() : ""],
								] as const
							)
								.filter(([, v]) => v)
								.map(([k, v]) => (
									<div key={k} className="contents">
										<dt className="text-muted-foreground">{k}</dt>
										<dd>{v}</dd>
									</div>
								))}
						</dl>

						<NodeScan node={node} onDone={onScanned} />

						<h3 className="font-medium mb-2">
							<Trans>IP addresses</Trans>
						</h3>
						{(node.ips?.length ?? 0) === 0 ? (
							<p className="text-sm text-muted-foreground mb-6">
								<Trans>Not in any ARP table.</Trans>
							</p>
						) : (
							<table className="text-sm w-full mb-6">
								<thead className="text-muted-foreground border-b">
									<tr className="[&>th]:py-1.5 [&>th]:pe-3 [&>th]:text-start [&>th]:font-normal">
										<th>IP</th>
										<th>
											<Trans>ARP table of</Trans>
										</th>
										<th>
											<Trans>Interface</Trans>
										</th>
										<th>
											<Trans>Seen</Trans>
										</th>
									</tr>
								</thead>
								<tbody>
									{node.ips?.map((ip) => (
										<tr key={ip.ip} className="border-b last:border-0 [&>td]:py-1.5 [&>td]:pe-3">
											<td className="font-mono text-[0.8rem]">{ip.ip}</td>
											<td>{ip.router}</td>
											<td>{ip.port}</td>
											<td className="text-nowrap">{ago(ip.seen)}</td>
										</tr>
									))}
								</tbody>
							</table>
						)}

						<h3 className="font-medium mb-2">
							<Trans>Seen on</Trans>
						</h3>
						{(node.sightings?.length ?? 0) === 0 ? (
							<p className="text-sm text-muted-foreground">
								{node.via === "wireless" ? (
									<Trans>
										Not in any switch's MAC table; a wireless client of {node.device_name}, from the access point's ARP
										table.
									</Trans>
								) : (
									<Trans>Not in any switch's MAC table; known from ARP only.</Trans>
								)}
							</p>
						) : (
							<table className="text-sm w-full">
								<thead className="text-muted-foreground border-b">
									<tr className="[&>th]:py-1.5 [&>th]:pe-3 [&>th]:text-start [&>th]:font-normal">
										<th>
											<Trans>Switch</Trans>
										</th>
										<th>
											<Trans>Port</Trans>
										</th>
										<th>VLAN</th>
										<th>
											<Trans>MACs</Trans>
										</th>
										<th />
									</tr>
								</thead>
								<tbody>
									{node.sightings?.map((s, i) => (
										<tr key={i} className="border-b last:border-0 [&>td]:py-1.5 [&>td]:pe-3">
											<td>{s.device}</td>
											<td>{s.port}</td>
											<td className="tabular-nums">{s.vlan || ""}</td>
											<td className="tabular-nums">{s.macs}</td>
											<td className="text-muted-foreground text-xs">
												{s.uplink ? t`uplink to ${s.via}` : t`access port`}
											</td>
										</tr>
									))}
								</tbody>
							</table>
						)}
					</>
				)}
			</SheetContent>
		</Sheet>
	)
}

export default memo(() => (
	<FeatureGate name="nodes" title={<Trans>Nodes</Trans>}>
		<Page />
	</FeatureGate>
))
