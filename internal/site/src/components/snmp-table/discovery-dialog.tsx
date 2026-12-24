import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { LoaderCircleIcon, RadarIcon } from "lucide-react"
import { useEffect, useMemo, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { useToast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"
import { cn } from "@/lib/utils"
import { type DiscoveryCredential, snmpDiscovery, snmpProfileLabels } from "@/lib/snmp"
import { $systems } from "@/lib/stores"
import type { SnmpDeviceRecord, SnmpDiscoveryState } from "@/types"

/**
 * Runs SNMP discovery on an agent: the agent scans the given ranges (and optionally
 * LLDP/CDP neighbors) from its own network, and found devices can be added.
 */
export function SnmpDiscoveryDialog({
	open,
	setOpen,
	systemId,
	onAdded,
}: {
	open: boolean
	setOpen: (open: boolean) => void
	systemId?: string
	onAdded?: () => void
}) {
	const { t } = useLingui()
	const { toast } = useToast()
	const allSystems = useStore($systems)
	const systems = useMemo(
		() => allSystems.filter((s) => s.info?.snc && s.status === "up").sort((a, b) => a.name.localeCompare(b.name)),
		[allSystems]
	)
	const [system, setSystem] = useState(systemId || "")
	const [ranges, setRanges] = useState("")
	// scan the addresses the Nodes app knows (each run adds switches, whose tables bring more)
	const [source, setSource] = useState<"nodes" | "ranges">("nodes")
	const [nodeCount, setNodeCount] = useState<number | null>(null)
	const [communities, setCommunities] = useState("public")
	const [useV3, setUseV3] = useState(false)
	const [v3, setV3] = useState<DiscoveryCredential>({ version: "3", user: "", authProto: "SHA", authPass: "", privProto: "AES", privPass: "" })
	const [neighbors, setNeighbors] = useState(true)
	const [maxHosts, setMaxHosts] = useState(65536)
	const [interval, setInterval_] = useState(60)
	const [state, setState] = useState<SnmpDiscoveryState | null>(null)
	const [selected, setSelected] = useState<Set<string>>(new Set())
	const [known, setKnown] = useState<Set<string>>(new Set())
	const [adding, setAdding] = useState(false)
	const credsRef = useRef<DiscoveryCredential[]>([])
	const knownRef = useRef(known)
	knownRef.current = known
	const systemRef = useRef(system)
	systemRef.current = system
	const timer = useRef<ReturnType<typeof setTimeout>>(undefined)

	useEffect(() => {
		if (!open) return
		setSystem((cur) => cur || systemId || systems[0]?.id || "")
	}, [open, systemId, systems])

	// how many nodes with an address the chosen agent's system has
	useEffect(() => {
		if (!open || !system) return
		pb.collection("network_nodes")
			.getList(1, 1, { filter: pb.filter("system = {:s} && ip != ''", { s: system }), fields: "id", requestKey: "disc-nodes" })
			.then((r) => {
				setNodeCount(r.totalItems)
				if (!r.totalItems) setSource("ranges")
			})
			.catch(() => setNodeCount(null))
	}, [open, system])

	// pick up a job that is still running on the agent, and load known hosts
	useEffect(() => {
		if (!open || !system) return
		pb.collection<SnmpDeviceRecord>("snmp_devices")
			.getFullList({ fields: "host", requestKey: null })
			.then((items) => setKnown(new Set(items.map((d) => d.host))))
			.catch(() => {})
		snmpDiscovery(system, "status")
			.then((s) => {
				if (s.running || s.found?.length) setState({ ...s, found: s.found ?? [] })
				if (s.running) poll()
			})
			.catch(() => {})
		return () => clearTimeout(timer.current)
	}, [open, system])

	function poll() {
		clearTimeout(timer.current)
		timer.current = setTimeout(async () => {
			try {
				const s = await snmpDiscovery(systemRef.current, "status")
				s.found = s.found ?? []
				setState(s)
				if (s.running) poll()
				else setSelected(new Set(s.found.filter((d) => !knownRef.current.has(d.host)).map((d) => d.host)))
			} catch (e) {
				toast({ title: t`Discovery status failed`, description: (e as Error)?.message, variant: "destructive" })
			}
		}, 1500)
	}

	function credentials(): DiscoveryCredential[] {
		const creds: DiscoveryCredential[] = communities
			.split(/[\s,]+/)
			.filter(Boolean)
			.map((c) => ({ version: "2c", community: c }))
		if (useV3 && v3.user) creds.unshift({ ...v3, version: "3" })
		return creds
	}

	async function start() {
		const creds = credentials()
		if (!system || (source === "ranges" && !ranges.trim()) || !creds.length) {
			toast({ title: t`Choose an agent, ranges and at least one credential`, variant: "destructive" })
			return
		}
		credsRef.current = creds
		setSelected(new Set())
		try {
			const s = await snmpDiscovery(system, "start", {
				ranges: source === "ranges" ? ranges.split(/[\n,;]+/).map((r) => r.trim()).filter(Boolean) : [],
				fromNodes: source === "nodes",
				credentials: creds,
				neighbors,
				maxHosts,
			})
			setState(s)
			poll()
		} catch (e) {
			toast({ title: t`Discovery failed`, description: (e as Error)?.message, variant: "destructive" })
		}
	}

	async function cancel() {
		try {
			setState(await snmpDiscovery(system, "cancel"))
			poll()
		} catch {}
	}

	async function addSelected() {
		if (!state) return
		const creds = credsRef.current.length ? credsRef.current : credentials()
		const items = state.found.filter((d) => selected.has(d.host))
		setAdding(true)
		let ok = 0
		const errors: string[] = []
		// seed with the names already in use on this system so we don't collide with them
		// (device names are unique per system), avoiding opaque "Failed to create record" errors
		const usedNames = new Set<string>()
		try {
			const existing = await pb
				.collection("snmp_devices")
				.getFullList({ filter: pb.filter("system = {:s}", { s: system }), fields: "name", requestKey: null })
			for (const r of existing as unknown as { name: string }[]) usedNames.add(r.name)
		} catch {}
		for (const d of items) {
			const cred = creds[d.cred] || creds[0]
			// name from the device's short sysName; for an IP-only host use the whole address
			// (splitting the host on "." would turn 10.10.240.1 into just "10" and collide)
			const isIp = /^\d{1,3}(\.\d{1,3}){3}$/.test(d.sysName?.trim() ?? "")
			const base = (d.sysName ? (isIp ? d.sysName.trim() : d.sysName.split(".")[0]) : "") || d.host
			let name = base
			if (usedNames.has(name)) {
				name = `${base}-${d.host}`
				for (let n = 2; usedNames.has(name); n++) name = `${base}-${d.host}-${n}`
			}
			usedNames.add(name)
			try {
				await pb.collection("snmp_devices").create(
					{
						system,
						name,
						host: d.host,
						version: cred?.version || "2c",
						community: cred?.community || "",
						user: cred?.user || "",
						authProto: cred?.authProto || "",
						authPass: cred?.authPass || "",
						privProto: cred?.privProto || "",
						privPass: cred?.privPass || "",
						interval,
						enabled: true,
						notes: `Discovered ${new Date().toLocaleDateString()}${d.via && d.via !== "scan" ? ` via ${d.via}` : ""}`,
					},
					{ requestKey: null }
				)
				ok++
			} catch (e) {
				// PocketBase returns a generic "Failed to create record." — dig out the field
				// error (e.g. a duplicate name) so the toast says what actually went wrong
				const data = (e as { response?: { data?: Record<string, { message?: string }> } })?.response?.data
				const fields = data
					? Object.entries(data)
							.map(([k, v]) => `${k}: ${v?.message || "invalid"}`)
							.join(", ")
					: ""
				errors.push(`${d.host}: ${fields || (e as Error)?.message}`)
			}
		}
		setAdding(false)
		setKnown((cur) => new Set([...cur, ...items.map((d) => d.host)]))
		setSelected(new Set())
		toast({
			title: t`${ok} devices added`,
			description: errors.length ? errors.slice(0, 3).join("; ") : undefined,
			variant: errors.length ? "destructive" : "default",
		})
		if (ok) onAdded?.()
	}

	const running = !!state?.running
	const found = state?.found ?? []
	const pct = state?.total ? Math.round((state.probed / state.total) * 100) : 0

	return (
		<Dialog open={open} onOpenChange={setOpen}>
			<DialogContent className="max-w-4xl max-h-[92vh] overflow-y-auto">
				<DialogHeader>
					<DialogTitle className="flex items-center gap-2">
						<RadarIcon className="size-5" />
						<Trans>SNMP discovery</Trans>
					</DialogTitle>
					<DialogDescription>
						<Trans>
							The agent scans from its own network with the given credentials. With neighbors on, it also follows LLDP
							and CDP neighbors of the devices it finds. Hosts that run SNMP but take none of the credentials are
							listed too.
						</Trans>
					</DialogDescription>
				</DialogHeader>
				<div className="grid sm:grid-cols-2 gap-x-4 gap-y-3">
					<div className="grid gap-1.5">
						<Label>
							<Trans>Agent</Trans>
						</Label>
						<Select value={system} onValueChange={setSystem} disabled={running}>
							<SelectTrigger>
								<SelectValue placeholder={t`Select a system`} />
							</SelectTrigger>
							<SelectContent>
								{systems.map((s) => (
									<SelectItem key={s.id} value={s.id}>
										{s.name}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
					</div>
					<div className="grid gap-1.5">
						<Label>
							<Trans>Communities (v2c, tried in order)</Trans>
						</Label>
						<Input value={communities} onChange={(e) => setCommunities(e.target.value)} disabled={running} />
					</div>
					<div className="grid gap-1.5 sm:col-span-2">
						<Label>
							<Trans>Addresses</Trans>
						</Label>
						<div className="flex flex-wrap gap-2">
							<Button
								type="button"
								size="sm"
								variant={source === "nodes" ? "default" : "outline"}
								onClick={() => setSource("nodes")}
								disabled={running || !nodeCount}
							>
								<Trans>Nodes table{nodeCount != null ? ` (${nodeCount})` : ""}</Trans>
							</Button>
							<Button
								type="button"
								size="sm"
								variant={source === "ranges" ? "default" : "outline"}
								onClick={() => setSource("ranges")}
								disabled={running}
							>
								<Trans>Ranges</Trans>
							</Button>
						</div>
						{source === "nodes" && (
							<p className="text-xs text-muted-foreground leading-relaxed">
								<Trans>
									The addresses the Nodes app knows on this agent's system, starting with its own neighbours, without
									the devices already polled. Each run adds switches whose MAC and ARP tables bring in more nodes, so
									the next run reaches further.
								</Trans>
							</p>
						)}
					</div>
					<div className={cn("grid gap-1.5 sm:col-span-2", source === "nodes" && "hidden")}>
						<Label>
							<Trans>Ranges: IPs, CIDRs or ranges, one per line</Trans>
						</Label>
						<Textarea
							rows={3}
							className="font-mono text-xs"
							value={ranges}
							placeholder={"10.0.0.0/24\n10.0.1.10-10.0.1.50\n192.168.5.1"}
							onChange={(e) => setRanges(e.target.value)}
							disabled={running}
						/>
					</div>
					<div className="flex items-center gap-2">
						<Switch checked={neighbors} onCheckedChange={setNeighbors} id="disc-nb" disabled={running} />
						<Label htmlFor="disc-nb">
							<Trans>Follow LLDP/CDP neighbors</Trans>
						</Label>
					</div>
					<div className="flex items-center gap-2">
						<Switch checked={useV3} onCheckedChange={setUseV3} id="disc-v3" disabled={running} />
						<Label htmlFor="disc-v3">
							<Trans>Also try an SNMPv3 user</Trans>
						</Label>
					</div>
					{useV3 && (
						<div className="grid grid-cols-2 sm:grid-cols-5 gap-2 sm:col-span-2">
							<Input placeholder={t`User`} value={v3.user} onChange={(e) => setV3({ ...v3, user: e.target.value })} />
							<Select value={v3.authProto} onValueChange={(val) => setV3({ ...v3, authProto: val })}>
								<SelectTrigger>
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									{["MD5", "SHA", "SHA224", "SHA256", "SHA384", "SHA512"].map((p) => (
										<SelectItem key={p} value={p}>
											{p}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
							<Input
								type="password"
								placeholder={t`Auth password`}
								value={v3.authPass}
								onChange={(e) => setV3({ ...v3, authPass: e.target.value })}
							/>
							<Select value={v3.privProto || "none"} onValueChange={(val) => setV3({ ...v3, privProto: val === "none" ? "" : val })}>
								<SelectTrigger>
									<SelectValue />
								</SelectTrigger>
								<SelectContent>
									{["none", "DES", "AES", "AES192", "AES256"].map((p) => (
										<SelectItem key={p} value={p}>
											{p}
										</SelectItem>
									))}
								</SelectContent>
							</Select>
							<Input
								type="password"
								placeholder={t`Privacy password`}
								value={v3.privPass}
								onChange={(e) => setV3({ ...v3, privPass: e.target.value })}
							/>
						</div>
					)}
					<div className="grid gap-1.5">
						<Label>
							<Trans>Max addresses</Trans>
						</Label>
						<Input
							type="number"
							min={1}
							max={65536}
							value={maxHosts}
							onChange={(e) => setMaxHosts(Math.min(65536, Number(e.target.value) || 65536))}
							disabled={running}
						/>
					</div>
					<div className="grid gap-1.5">
						<Label>
							<Trans>Poll interval for added devices (seconds)</Trans>
						</Label>
						<Input type="number" value={interval} onChange={(e) => setInterval_(Number(e.target.value) || 60)} />
					</div>
				</div>

				{state && (
					<div className="grid gap-2">
						<div className="flex items-center gap-3 text-sm">
							{running && <LoaderCircleIcon className="animate-spin size-4" />}
							<span>
								{running ? <Trans>Scanning</Trans> : <Trans>Finished</Trans>} · {state.probed} / {state.total} ·{" "}
								<Trans>{found.length} found</Trans>
								{state.error ? ` · ${state.error}` : ""}
							</span>
						</div>
						<div className="h-1.5 w-full rounded bg-muted overflow-hidden">
							<div className="h-full bg-primary transition-all" style={{ width: `${pct}%` }} />
						</div>
						{found.length > 0 && (
							<div className="max-h-80 overflow-auto border rounded-md">
								<table className="w-full text-xs">
									<thead className="sticky top-0 bg-background border-b">
										<tr className="text-left">
											<th className="p-2 w-8">
												<Checkbox
													checked={found.length > 0 && found.every((d) => selected.has(d.host) || known.has(d.host))}
													onCheckedChange={(c) =>
														setSelected(c ? new Set(found.filter((d) => !known.has(d.host)).map((d) => d.host)) : new Set())
													}
												/>
											</th>
											<th className="p-2">Host</th>
											<th className="p-2">sysName</th>
											<th className="p-2">
												<Trans>Device</Trans>
											</th>
											<th className="p-2">
												<Trans>Found via</Trans>
											</th>
										</tr>
									</thead>
									<tbody>
										{found.map((d) => {
											const isKnown = known.has(d.host)
											return (
												<tr key={d.host} className="border-b last:border-0 align-top">
													<td className="p-2">
														<Checkbox
															disabled={isKnown}
															checked={selected.has(d.host)}
															onCheckedChange={(c) =>
																setSelected((cur) => {
																	const next = new Set(cur)
																	c ? next.add(d.host) : next.delete(d.host)
																	return next
																})
															}
														/>
													</td>
													<td className="p-2 font-mono">{d.host}</td>
													<td className="p-2">
														{d.sysName}
														{isKnown && (
															<span className="ms-1 text-muted-foreground">
																(<Trans>added</Trans>)
															</span>
														)}
													</td>
													<td className="p-2 max-w-80">
														<div>
															{[d.vendor, d.model, ...(d.profiles || []).map((p) => snmpProfileLabels[p] || p)]
																.filter(Boolean)
																.join(" · ")}
														</div>
														<div className="text-muted-foreground truncate" title={d.sysDescr}>
															{d.sysDescr}
														</div>
													</td>
													<td className="p-2 text-muted-foreground">{d.via}</td>
												</tr>
											)
										})}
									</tbody>
								</table>
							</div>
						)}
						{(state.noCredential?.length ?? 0) > 0 && (
							<div className="text-xs border rounded-md p-2.5">
								<p className="font-medium mb-1 flex items-center gap-1.5">
									<span className="size-2 rounded-full bg-orange-500" />
									<Trans>
										SNMP runs on {state.noCredential?.length} more hosts, but none of these credentials worked:
									</Trans>
								</p>
								<p className="text-muted-foreground leading-relaxed">
									{state.noCredential?.map((n, i) => (
										<span key={n.host}>
											{i > 0 && ", "}
											<span className="font-mono">{n.host}</span>
											{n.maker && ` (${n.maker})`}
										</span>
									))}
								</p>
								<p className="text-muted-foreground mt-1">
									<Trans>They are listed under the Nodes table too. Add their community above and run it again.</Trans>
								</p>
							</div>
						)}
					</div>
				)}

				<DialogFooter className="gap-2">
					{running ? (
						<Button variant="outline" onClick={cancel}>
							<Trans>Stop</Trans>
						</Button>
					) : (
						<Button variant="outline" onClick={start} disabled={!system}>
							<Trans>Start discovery</Trans>
						</Button>
					)}
					<Button onClick={addSelected} disabled={running || adding || selected.size === 0}>
						{adding && <LoaderCircleIcon className="animate-spin size-4 me-2" />}
						<Trans>Add {selected.size} devices</Trans>
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	)
}
