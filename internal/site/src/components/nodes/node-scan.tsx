import { Trans, useLingui } from "@lingui/react/macro"
import { ExternalLinkIcon, LoaderCircleIcon, RadarIcon, TriangleAlertIcon } from "lucide-react"
import { useCallback, useEffect, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { isReadOnlyUser, pb } from "@/lib/api"
import { cn } from "@/lib/utils"
import type { NetworkNodeRecord } from "@/types"

/**
 * Security scan of a node in the Nodes app (fork addition): open ports and services
 * (nmap), the top known vulnerabilities (vulners), and the response time over ICMP,
 * or TCP when the node doesn't answer pings. The hub saves the last scan per node.
 */

interface Port {
	proto: string
	port: number
	state: string
	service?: string
	product?: string
	version?: string
	rttMs?: number
	vulns?: number
}
interface Vuln {
	id: string
	cvss: number
	type?: string
	exploit?: boolean
	port?: number
	proto?: string
	service?: string
	url?: string
}
interface Rtt {
	method: "icmp" | "tcp"
	ms: number
	minMs?: number
	maxMs?: number
	sent?: number
	got?: number
	port?: number
}
interface ScanState {
	ip?: string
	running?: boolean
	started?: number
	finished?: number
	error?: string
	agent?: string
	saved?: boolean
	by?: string
	result?: {
		hostUp: boolean
		ports: Port[] | null
		rtt?: Rtt
		vulns: Vuln[] | null
		vulnTotal: number
		vulnersRan: boolean
		notes?: string[]
		nmapVersion?: string
		seconds?: number
	}
}

function errMsg(e: unknown) {
	const x = e as { message?: string; response?: { message?: string } }
	return x?.response?.message || x?.message || String(e)
}

function severity(cvss: number) {
	if (cvss >= 9) return { label: "Critical", cls: "bg-red-600 text-white" }
	if (cvss >= 7) return { label: "High", cls: "bg-orange-500 text-white" }
	if (cvss >= 4) return { label: "Medium", cls: "bg-amber-400 text-black" }
	if (cvss > 0) return { label: "Low", cls: "bg-sky-500 text-white" }
	return { label: "", cls: "bg-muted text-muted-foreground" }
}

function ms(v: number) {
	return v < 10 ? v.toFixed(2) : v < 100 ? v.toFixed(1) : Math.round(v).toString()
}

function elapsed(from: number) {
	const s = Math.max(0, Math.round((Date.now() - from) / 1000))
	return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`
}

export function NodeScan({ node, onDone }: { node: NetworkNodeRecord; onDone?: () => void }) {
	const { t } = useLingui()
	const ips = [...new Set([node.ip, ...(node.ips?.map((x) => x.ip) ?? [])].filter(Boolean))]
	const [ip, setIp] = useState(node.ip || ips[0] || "")
	const [scan, setScan] = useState<ScanState | null>(null)
	const [error, setError] = useState("")
	const [busy, setBusy] = useState(false)
	const [, tick] = useState(0)
	const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
	const readOnly = isReadOnlyUser()

	const load = useCallback(async () => {
		try {
			const r = await pb.send<ScanState>(`/api/beszel/nodes/${node.id}/scan`, {})
			setScan(r)
			return r
		} catch (e) {
			setError(errMsg(e))
			return null
		}
	}, [node.id])

	// read the saved scan, and keep reading while one runs
	useEffect(() => {
		let stop = false
		setScan(null)
		setError("")
		setIp(node.ip || ips[0] || "")
		const poll = async () => {
			const r = await load()
			if (!stop && r?.running) timer.current = setTimeout(poll, 3000)
		}
		poll()
		return () => {
			stop = true
			clearTimeout(timer.current)
		}
		// eslint-disable-next-line react-hooks/exhaustive-deps
	}, [node.id, load])

	// elapsed-time display while running
	useEffect(() => {
		if (!scan?.running) return
		const i = setInterval(() => tick((n) => n + 1), 1000)
		return () => clearInterval(i)
	}, [scan?.running])

	// tell the table when a scan finishes, so its mark updates
	const wasRunning = useRef(false)
	useEffect(() => {
		if (wasRunning.current && scan && !scan.running) onDone?.()
		wasRunning.current = !!scan?.running
	}, [scan, onDone])

	const start = async () => {
		setBusy(true)
		setError("")
		try {
			const r = await pb.send<ScanState>(`/api/beszel/nodes/${node.id}/scan`, { method: "POST", body: { ip } })
			setScan(r)
			clearTimeout(timer.current)
			const poll = async () => {
				const s = await load()
				if (s?.running) timer.current = setTimeout(poll, 3000)
			}
			timer.current = setTimeout(poll, 3000)
		} catch (e) {
			setError(errMsg(e))
		} finally {
			setBusy(false)
		}
	}

	const res = scan?.result
	const running = !!scan?.running

	return (
		<div className="mb-6">
			<div className="flex items-center justify-between gap-2 mb-2 flex-wrap">
				<h3 className="font-medium flex items-center gap-1.5">
					<RadarIcon className="size-4" />
					<Trans>Security scan</Trans>
				</h3>
				<div className="flex items-center gap-2">
					{ips.length > 1 && (
						<Select value={ip} onValueChange={setIp} disabled={running}>
							<SelectTrigger className="h-8 w-44 font-mono text-xs">
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								{ips.map((x) => (
									<SelectItem key={x} value={x} className="font-mono text-xs">
										{x}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					)}
					<Button
						size="sm"
						variant="outline"
						className="h-8"
						disabled={!ip || running || busy || readOnly}
						onClick={start}
						title={readOnly ? t`Read-only users can't start scans` : undefined}
					>
						{running || busy ? (
							<LoaderCircleIcon className="size-4 me-1.5 animate-spin" />
						) : (
							<RadarIcon className="size-4 me-1.5" />
						)}
						{running ? t`Scanning…` : scan?.finished ? t`Scan again` : t`Scan`}
					</Button>
				</div>
			</div>

			{!ip && (
				<p className="text-sm text-muted-foreground">
					<Trans>No IP address known for this node, so it can't be scanned.</Trans>
				</p>
			)}
			{error && (
				<p className="text-sm text-red-600 dark:text-red-400 flex items-start gap-1.5 mb-2">
					<TriangleAlertIcon className="size-4 shrink-0 mt-0.5" />
					{error}
				</p>
			)}
			{running && (
				<p className="text-sm text-muted-foreground mb-2">
					<Trans>
						Scanning {scan?.ip} from {scan?.agent}: open ports, service versions and known vulnerabilities. This
						usually takes one to three minutes; {elapsed(scan?.started ?? Date.now())} so far. You can close this and
						come back: the result is saved.
					</Trans>
				</p>
			)}
			{ip && !running && !scan?.finished && !error && scan && (
				<p className="text-sm text-muted-foreground">
					<Trans>
						Not scanned yet. A scan runs nmap with the vulners script from the agent that polls this node's switch
						and saves the result here.
					</Trans>
				</p>
			)}

			{scan?.finished && !running && (
				<>
					<p className="text-xs text-muted-foreground mb-3">
						{scan.ip} · {new Date(scan.finished).toLocaleString()}
						{scan.agent && <> · {t`from ${scan.agent}`}</>}
						{res?.seconds ? ` · ${Math.round(res.seconds)}s` : ""}
						{scan.by && ` · ${scan.by}`}
						{res?.nmapVersion && ` · nmap ${res.nmapVersion}`}
					</p>
					{scan.error && (
						<p className="text-sm text-red-600 dark:text-red-400 flex items-start gap-1.5 mb-2">
							<TriangleAlertIcon className="size-4 shrink-0 mt-0.5" />
							{scan.error}
						</p>
					)}
					{res && (
						<>
							<dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 text-sm mb-4">
								<dt className="text-muted-foreground">
									<Trans>Response time</Trans>
								</dt>
								<dd>
									{res.rtt ? (
										res.rtt.method === "icmp" ? (
											<>
												<span className="font-medium tabular-nums">{ms(res.rtt.ms)} ms</span>{" "}
												<span className="text-muted-foreground">
													ICMP · {ms(res.rtt.minMs ?? 0)}–{ms(res.rtt.maxMs ?? 0)} ms ·{" "}
													{t`${res.rtt.got}/${res.rtt.sent} replies`}
												</span>
											</>
										) : (
											<>
												<span className="font-medium tabular-nums">{ms(res.rtt.ms)} ms</span>{" "}
												<span className="text-muted-foreground">
													<Trans>
														TCP connect, no ICMP reply · {res.rtt.got} open ports timed, fastest {res.rtt.port}
													</Trans>
												</span>
											</>
										)
									) : (
										<span className="text-muted-foreground">
											<Trans>No reply to ICMP and no open TCP port to time</Trans>
										</span>
									)}
								</dd>
								<dt className="text-muted-foreground">
									<Trans>Open ports</Trans>
								</dt>
								<dd className="tabular-nums">{res.ports?.length ?? 0}</dd>
								<dt className="text-muted-foreground">
									<Trans>Vulnerabilities</Trans>
								</dt>
								<dd>
									{!res.vulnersRan ? (
										<span className="text-muted-foreground">
											<Trans>not checked</Trans>
										</span>
									) : res.vulnTotal ? (
										<span className="tabular-nums">
											{res.vulnTotal > 5 ? t`${res.vulnTotal} known, top 5 below` : t`${res.vulnTotal} known`}
										</span>
									) : (
										<Trans>none known</Trans>
									)}
								</dd>
							</dl>

							{(res.vulns?.length ?? 0) > 0 && (
								<div className="overflow-x-auto border rounded-md mb-4">
									<table className="w-full text-sm">
										<thead>
											<tr className="border-b text-left [&>th]:px-2 [&>th]:py-1.5 [&>th]:font-medium [&>th]:text-muted-foreground">
												<th>CVSS</th>
												<th>
													<Trans>Vulnerability</Trans>
												</th>
												<th>
													<Trans>Port / service</Trans>
												</th>
											</tr>
										</thead>
										<tbody>
											{res.vulns?.map((v) => {
												const sev = severity(v.cvss)
												return (
													<tr key={v.id} className="border-b last:border-0 [&>td]:px-2 [&>td]:py-1.5 align-top">
														<td className="whitespace-nowrap">
															<span
																className={cn(
																	"inline-block rounded px-1.5 py-0.5 text-xs font-semibold tabular-nums",
																	sev.cls
																)}
																title={sev.label}
															>
																{v.cvss.toFixed(1)}
															</span>
														</td>
														<td>
															{v.url ? (
																<a
																	href={v.url}
																	target="_blank"
																	rel="noopener noreferrer"
																	className="font-mono text-[0.8rem] hover:underline inline-flex items-center gap-1"
																>
																	{v.id}
																	<ExternalLinkIcon className="size-3 opacity-60" />
																</a>
															) : (
																<span className="font-mono text-[0.8rem]">{v.id}</span>
															)}
															{v.exploit && (
																<span className="ms-1.5 rounded bg-red-600/15 text-red-700 dark:text-red-400 px-1 py-px text-[0.7rem] font-medium">
																	<Trans>exploit</Trans>
																</span>
															)}
														</td>
														<td className="text-muted-foreground">
															{v.port}/{v.proto} {v.service && <span className="block text-xs">{v.service}</span>}
														</td>
													</tr>
												)
											})}
										</tbody>
									</table>
								</div>
							)}

							{(res.ports?.length ?? 0) > 0 && (
								<div className="overflow-x-auto border rounded-md mb-3">
									<table className="w-full text-sm">
										<thead>
											<tr className="border-b text-left [&>th]:px-2 [&>th]:py-1.5 [&>th]:font-medium [&>th]:text-muted-foreground">
												<th>
													<Trans>Port</Trans>
												</th>
												<th>
													<Trans>Service</Trans>
												</th>
												<th>
													<Trans>Product / version</Trans>
												</th>
												<th className="text-end!">TCP</th>
												<th className="text-end!">
													<Trans>Vulns</Trans>
												</th>
											</tr>
										</thead>
										<tbody>
											{res.ports?.map((p) => (
												<tr
													key={`${p.proto}${p.port}`}
													className="border-b last:border-0 [&>td]:px-2 [&>td]:py-1.5"
												>
													<td className="tabular-nums whitespace-nowrap">
														{p.port}/{p.proto}
													</td>
													<td>{p.service}</td>
													<td className="text-muted-foreground">
														{[p.product, p.version].filter(Boolean).join(" ")}
													</td>
													<td className="text-end tabular-nums whitespace-nowrap">
														{p.rttMs != null ? `${ms(p.rttMs)} ms` : ""}
													</td>
													<td
														className={cn(
															"text-end tabular-nums",
															p.vulns ? "text-orange-600 dark:text-orange-400 font-medium" : ""
														)}
													>
														{p.vulns || ""}
													</td>
												</tr>
											))}
										</tbody>
									</table>
								</div>
							)}
							{res.notes?.map((n) => (
								<p key={n} className="text-xs text-muted-foreground mb-1">
									{n}
								</p>
							))}
						</>
					)}
				</>
			)}
		</div>
	)
}
