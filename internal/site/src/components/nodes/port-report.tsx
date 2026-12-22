import { Trans, useLingui } from "@lingui/react/macro"
import { LoaderCircleIcon, RefreshCwIcon } from "lucide-react"
import { useCallback, useEffect, useState } from "react"
import { VendorIcon } from "@/components/nodes/vendor-icon"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { pb } from "@/lib/api"
import { cn, formatNumber } from "@/lib/utils"

/**
 * Nodes reports (fork addition): the 20 switch ports nodes are connected to with the most
 * errors, or the most traffic, over the last hours, with the nodes on each port.
 */

export type ReportKind = "errors" | "traffic"

interface ReportNode {
	id: string
	mac: string
	ip?: string
	vendor?: string
	icon?: string
}

interface ReportRow {
	device: string
	deviceName: string
	ifIndex: number
	port: string
	alias?: string
	oper?: number
	speed?: number
	inErr: number
	outErr: number
	inDisc: number
	outDisc: number
	inBytes: number
	outBytes: number
	seconds: number
	curIn: number
	curOut: number
	nodes: ReportNode[]
	nodeCount: number
}

/** bytes as KB, MB, GB… (decimal) */
function bytes(size: number) {
	const u = ["B", "KB", "MB", "GB", "TB", "PB"]
	let n = size
	let i = 0
	while (n >= 1000 && i < u.length - 1) {
		n /= 1000
		i++
	}
	return `${n < 10 && i ? n.toFixed(1) : Math.round(n)} ${u[i]}`
}

/** bytes per second as bits per second */
function rate(bps: number) {
	const u = ["bps", "Kbps", "Mbps", "Gbps", "Tbps"]
	let n = bps * 8
	let i = 0
	while (n >= 1000 && i < u.length - 1) {
		n /= 1000
		i++
	}
	return `${n < 10 && i ? n.toFixed(1) : Math.round(n)} ${u[i]}`
}

function speedLabel(bits?: number) {
	if (!bits) return ""
	if (bits >= 1e9) return `${bits / 1e9}G`
	if (bits >= 1e6) return `${bits / 1e6}M`
	return `${bits / 1e3}K`
}

function covered(seconds: number) {
	const h = Math.floor(seconds / 3600)
	const m = Math.round((seconds % 3600) / 60)
	return h ? `${h}h ${m}m` : `${m}m`
}

export function PortReport({
	kind,
	open,
	setOpen,
	icons,
	onSelectNode,
}: {
	kind: ReportKind
	open: boolean
	setOpen: (open: boolean) => void
	icons: Record<string, string>
	onSelectNode: (id: string) => void
}) {
	const { t } = useLingui()
	const [hours, setHours] = useState("24")
	const [rows, setRows] = useState<ReportRow[] | null>(null)
	const [error, setError] = useState("")
	const [loading, setLoading] = useState(false)

	const load = useCallback(async () => {
		setLoading(true)
		setError("")
		try {
			const r = await pb.send<{ rows: ReportRow[] }>("/api/beszel/nodes/port-report", {
				query: { kind, hours },
			})
			setRows(r.rows ?? [])
		} catch (e) {
			const x = e as { response?: { message?: string }; message?: string }
			setError(x?.response?.message || x?.message || String(e))
		} finally {
			setLoading(false)
		}
	}, [kind, hours])

	useEffect(() => {
		if (open) load()
	}, [open, load])

	const errors = kind === "errors"
	const maxSeconds = Math.max(0, ...(rows ?? []).map((r) => r.seconds))

	return (
		<Dialog open={open} onOpenChange={setOpen}>
			<DialogContent className="w-[calc(100%-1rem)] max-w-6xl max-h-[90vh] overflow-auto p-4 sm:p-6">
				<DialogHeader>
					<DialogTitle>
						{errors ? <Trans>Top 20 ports by errors</Trans> : <Trans>Top 20 ports by traffic</Trans>}
					</DialogTitle>
					<DialogDescription>
						{errors ? (
							<Trans>
								Switch ports with nodes on them, ranked by input and output errors, then discards. Uplinks
								are left out.
							</Trans>
						) : (
							<Trans>
								Switch ports with nodes on them, ranked by bytes in and out. Uplinks are left out.
							</Trans>
						)}
					</DialogDescription>
				</DialogHeader>

				<div className="flex flex-wrap items-center gap-2">
					<Select value={hours} onValueChange={setHours}>
						<SelectTrigger className="h-8 w-36">
							<SelectValue />
						</SelectTrigger>
						<SelectContent>
							<SelectItem value="1">{t`Last hour`}</SelectItem>
							<SelectItem value="6">{t`Last 6 hours`}</SelectItem>
							<SelectItem value="24">{t`Last 24 hours`}</SelectItem>
						</SelectContent>
					</Select>
					<Button variant="outline" size="sm" className="h-8" onClick={load} disabled={loading}>
						{loading ? (
							<LoaderCircleIcon className="size-4 me-1.5 animate-spin" />
						) : (
							<RefreshCwIcon className="size-4 me-1.5" />
						)}
						<Trans>Refresh</Trans>
					</Button>
					{rows && rows.length > 0 && maxSeconds < Number(hours) * 3600 - 600 && (
						<span className="text-xs text-muted-foreground">
							<Trans>
								Counted for {covered(maxSeconds)} so far: totals start when the hub starts.
							</Trans>
						</span>
					)}
				</div>

				{error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
				{rows && rows.length === 0 && !error && (
					<p className="text-sm text-muted-foreground py-6 text-center">
						{errors ? (
							<Trans>No errors or discards on any node's port in this period.</Trans>
						) : (
							<Trans>No traffic counted yet. Totals build up from the next SNMP polls after the hub starts.</Trans>
						)}
					</p>
				)}
				{!rows && !error && <LoaderCircleIcon className="animate-spin size-6 opacity-60 mx-auto my-6" />}

				{rows && rows.length > 0 && (
					<div className="overflow-x-auto border rounded-md">
						<table className="w-full text-sm">
							<thead>
								<tr className="border-b text-left [&>th]:px-2 [&>th]:py-2 [&>th]:font-medium [&>th]:text-muted-foreground [&>th]:whitespace-nowrap">
									<th className="text-end!">#</th>
									<th>
										<Trans>Switch / port</Trans>
									</th>
									<th>
										<Trans>Nodes</Trans>
									</th>
									{errors ? (
										<>
											<th className="text-end!">
												<Trans>In errors</Trans>
											</th>
											<th className="text-end!">
												<Trans>Out errors</Trans>
											</th>
											<th className="text-end!">
												<Trans>Discards in / out</Trans>
											</th>
											<th className="text-end!">
												<Trans>Traffic</Trans>
											</th>
										</>
									) : (
										<>
											<th className="text-end!">
												<Trans>In</Trans>
											</th>
											<th className="text-end!">
												<Trans>Out</Trans>
											</th>
											<th className="text-end!">
												<Trans>Average in / out</Trans>
											</th>
											<th className="text-end!">
												<Trans>Use</Trans>
											</th>
											<th className="text-end!">
												<Trans>Now in / out</Trans>
											</th>
										</>
									)}
								</tr>
							</thead>
							<tbody>
								{rows.map((r, i) => {
									const avgIn = r.seconds ? r.inBytes / r.seconds : 0
									const avgOut = r.seconds ? r.outBytes / r.seconds : 0
									// busier direction against the port speed
									const use = r.speed ? (Math.max(avgIn, avgOut) * 8 * 100) / r.speed : 0
									return (
										<tr
											key={`${r.device}:${r.ifIndex}`}
											className="border-b last:border-0 align-top [&>td]:px-2 [&>td]:py-2"
										>
											<td className="text-end tabular-nums text-muted-foreground">{i + 1}</td>
											<td>
												<div className="flex items-center gap-1.5 whitespace-nowrap">
													<span
														className={cn(
															"size-2 rounded-full shrink-0",
															r.oper === 1 ? "bg-green-500" : r.oper ? "bg-red-500" : "bg-muted-foreground/40"
														)}
													/>
													<span className="font-medium">{r.port}</span>
													{r.speed ? <span className="text-xs text-muted-foreground">{speedLabel(r.speed)}</span> : null}
												</div>
												<div className="text-xs text-muted-foreground">
													{r.deviceName}
													{r.alias && ` · ${r.alias}`}
												</div>
											</td>
											<td>
												{r.nodes.slice(0, 3).map((n) => (
													<button
														key={n.id}
														type="button"
														className="flex items-center gap-1.5 hover:underline text-start"
														onClick={() => onSelectNode(n.id)}
													>
														<VendorIcon vendor={n.vendor ?? ""} code={n.icon} icons={icons} className="size-4" />
														<span className="font-mono text-xs">{n.ip || n.mac}</span>
														{n.vendor && <span className="text-xs text-muted-foreground truncate max-w-32">{n.vendor}</span>}
													</button>
												))}
												{r.nodeCount > 3 && (
													<span className="text-xs text-muted-foreground">
														<Trans>+{r.nodeCount - 3} more</Trans>
													</span>
												)}
											</td>
											{errors ? (
												<>
													<td className={cn("text-end tabular-nums", r.inErr && "text-red-600 dark:text-red-400 font-medium")}>
														{formatNumber(r.inErr)}
													</td>
													<td className={cn("text-end tabular-nums", r.outErr && "text-red-600 dark:text-red-400 font-medium")}>
														{formatNumber(r.outErr)}
													</td>
													<td className="text-end tabular-nums whitespace-nowrap">
														{formatNumber(r.inDisc)} / {formatNumber(r.outDisc)}
													</td>
													<td className="text-end tabular-nums whitespace-nowrap text-muted-foreground">
														{bytes(r.inBytes + r.outBytes)}
													</td>
												</>
											) : (
												<>
													<td className="text-end tabular-nums whitespace-nowrap font-medium">{bytes(r.inBytes)}</td>
													<td className="text-end tabular-nums whitespace-nowrap font-medium">{bytes(r.outBytes)}</td>
													<td className="text-end tabular-nums whitespace-nowrap">
														{rate(avgIn)} / {rate(avgOut)}
													</td>
													<td
														className={cn(
															"text-end tabular-nums",
															use >= 80 ? "text-red-600 dark:text-red-400 font-medium" : use >= 50 && "text-amber-600"
														)}
													>
														{r.speed ? `${use < 1 ? use.toFixed(1) : Math.round(use)}%` : ""}
													</td>
													<td className="text-end tabular-nums whitespace-nowrap text-muted-foreground">
														{rate(r.curIn)} / {rate(r.curOut)}
													</td>
												</>
											)}
										</tr>
									)
								})}
							</tbody>
						</table>
					</div>
				)}
			</DialogContent>
		</Dialog>
	)
}
