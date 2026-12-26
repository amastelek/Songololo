import { t } from "@lingui/core/macro"
import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { getPagePath } from "@nanostores/router"
import { GhostIcon, LoaderCircleIcon, PlayIcon, RouteIcon, ServerIcon, SquareIcon, TriangleAlertIcon, XIcon } from "lucide-react"
import { atom } from "nanostores"
import { memo, type ReactNode, useEffect, useMemo, useRef, useState } from "react"
import { $router, Link } from "@/components/router"
import { FooterRepoLink } from "@/components/footer-repo-link"
import { DeviceTypeIcon } from "@/components/snmp-table/device-type"
import { AgentSelect, useAgent } from "@/components/tools/agent-select"
import { useVendorIcons, vendorSlug } from "@/components/nodes/vendor-icon"
import { BgpTool } from "@/components/tools/bgp-tool"
import { PerfTool } from "@/components/tools/perf-tool"
import { PingTool } from "@/components/tools/ping-tool"
import { StatusTool } from "@/components/tools/status-tool"
import { SubnetTool } from "@/components/tools/subnet-tool"
import { Songololo } from "@/components/tools/songololo"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { isReadOnlyUser, pb } from "@/lib/api"
import {
	addReport,
	formatMs,
	type GraphNode,
	type Health,
	type Hop,
	healthOf,
	lossOf,
	MAX_TARGETS,
	parseTargets,
	shownHops,
	type Trace,
	type TraceResult,
	traceGraph,
	traceRails,
} from "@/lib/nettrace"
import { $allSystemsById } from "@/lib/stores"
import { cn } from "@/lib/utils"

/** Network tools (fork addition), run by an agent: a traceroute with trippy, a ping, and iperf3. */
export default memo(function Tools() {
	const { t } = useLingui()
	useEffect(() => {
		document.title = `${t`Network tools`} / Songololo`
	}, [t])
	const [bgp, setBgp] = useState(false)
	return (
		<>
			{/* the tools stay as they are, and go on, while another one is shown */}
			<Tabs defaultValue="trace" className="grid gap-4" onValueChange={(v) => v === "bgp" && setBgp(true)}>
				<TabsList className="w-fit max-w-full justify-start overflow-x-auto">
					<TabsTrigger value="trace">
						<Trans>Traceroute</Trans>
					</TabsTrigger>
					<TabsTrigger value="ping">
						<Trans>Ping</Trans>
					</TabsTrigger>
					<TabsTrigger value="perf">
						<Trans>Performance</Trans>
					</TabsTrigger>
					<TabsTrigger value="subnet">
						<Trans>Subnets</Trans>
					</TabsTrigger>
					<TabsTrigger value="bgp">
						<Trans>BGP info</Trans>
					</TabsTrigger>
					<TabsTrigger value="status">
						<Trans>Status pages</Trans>
					</TabsTrigger>
				</TabsList>
				<TabsContent value="trace" forceMount className="mt-0 data-[state=inactive]:hidden">
					<TraceTool />
				</TabsContent>
				<TabsContent value="ping" forceMount className="mt-0 data-[state=inactive]:hidden">
					<PingTool />
				</TabsContent>
				<TabsContent value="perf" forceMount className="mt-0 data-[state=inactive]:hidden">
					<PerfTool />
				</TabsContent>
				<TabsContent value="subnet" className="mt-0 min-w-0">
					<SubnetTool />
				</TabsContent>
				{/* it asks RIPE as soon as it is there, so not before it is wanted */}
				<TabsContent value="bgp" forceMount={bgp || undefined} className="mt-0 min-w-0 data-[state=inactive]:hidden">
					<BgpTool />
				</TabsContent>
				<TabsContent value="status" className="mt-0 min-w-0">
					<StatusTool />
				</TabsContent>
			</Tabs>
			<FooterRepoLink />
		</>
	)
})

/** what the hub knows about an address */
interface Known {
	name: string
	type?: string
	vendor?: string
	system: string
}
/** the network an address belongs to */
interface Asn {
	asn: string
	name?: string
	prefix?: string
	/** file of its logo on the hub */
	icon?: string
	/** how it is known when nobody announces the address */
	via?: "exchange" | "name"
}
interface Run {
	target: string
	trace?: Trace
	error?: string
	/** the hub itself didn't answer: it is tried again */
	away?: boolean
}
/** by address; what is learned in one trace is good for the next */
const $asn = atom<Record<string, Asn>>({})

type Protocol = "icmp" | "udp" | "tcp"

const COLORS = ["var(--chart-1)", "var(--chart-2)", "var(--chart-4)"]
const HEALTH: Record<Health, string> = {
	good: "bg-green-500",
	warn: "bg-amber-500",
	bad: "bg-red-500",
	unknown: "bg-muted-foreground/40",
}
/** a trace that is left alone stops by itself */
const MAX_RUN = 15 * 60_000
const FIRST_ROUNDS = 2
const ROUNDS = 5

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

function TraceTool() {
	const { t } = useLingui()
	const { agents, systems, system, setChosen } = useAgent()
	const [text, setText] = useState("")
	const [protocol, setProtocol] = useState<Protocol>("icmp")
	const [port, setPort] = useState("")
	const [problem, setProblem] = useState("")
	const [canEdit, setCanEdit] = useState(false)
	const [runs, setRuns] = useState<Run[]>([])
	const [known, setKnown] = useState<Record<string, Known>>({})
	const [from, setFrom] = useState("")
	const [active, setActive] = useState(0)
	const session = useRef(0)

	// the targets to start with are a setting of the hub
	useEffect(() => {
		pb.send<{ targets: string[]; canEdit: boolean }>("/api/beszel/tools/settings", { requestKey: null })
			.then((st) => {
				setCanEdit(st.canEdit)
				setText((cur) => cur || st.targets.join(", "))
			})
			.catch(() => {})
	}, [])

	// leaving the page stops it
	useEffect(
		() => () => {
			session.current++
		},
		[]
	)

	function stop() {
		session.current++
		setActive(0)
	}

	function start() {
		const targets = parseTargets(text)
		if (!targets.length) return setProblem(t`Type an address or a host name.`)
		if (targets.length > MAX_TARGETS) return setProblem(t`At most ${MAX_TARGETS} targets at a time.`)
		if (!system) return setProblem(t`There is no agent to trace from.`)
		setProblem("")
		setRuns(targets.map((target) => ({ target })))
		setKnown({})
		setFrom(system)
		const me = ++session.current
		const until = Date.now() + MAX_RUN
		const body = { system, protocol, port: protocol === "icmp" ? 0 : Number(port) || 0 }
		setActive(targets.length)
		for (const [i, target] of targets.entries()) {
			const update = (change: (r: Run) => Run) => setRuns((cur) => cur.map((r, k) => (k === i ? change(r) : r)))
			const loop = async () => {
				let rounds = FIRST_ROUNDS
				let failures = 0
				while (session.current === me && Date.now() < until) {
					if (document.hidden) {
						await sleep(1000)
						continue
					}
					try {
						const r = await pb.send<{ result: TraceResult; known: Record<string, Known>; asn?: Record<string, Asn> }>("/api/beszel/tools/trace", {
							method: "POST",
							body: { ...body, target, rounds },
							requestKey: null,
						})
						if (session.current !== me) return
						failures = 0
						rounds = ROUNDS
						setKnown((k) => ({ ...k, ...r.known }))
						$asn.set({ ...$asn.get(), ...r.asn })
						update((x) => ({ ...x, error: undefined, away: false, trace: addReport(x.trace, r.result) }))
					} catch (e) {
						if (session.current !== me) return
						const x = e as { status?: number; response?: { message?: string }; message?: string }
						// no answer at all, or a proxy's: the hub restarts, or the network is down
						if (!x.status || (x.status >= 502 && x.status <= 504)) {
							update((r) => ({ ...r, error: undefined, away: true }))
							await sleep(3000)
							continue
						}
						update((r) => ({ ...r, away: false, error: x?.response?.message || x?.message || String(e) }))
						// a wrong name stays wrong; a trace that worked may go on, once the agent is back too
						if (rounds === FIRST_ROUNDS || ++failures > 15) return
						await sleep(5000)
					}
				}
			}
			loop().finally(() => session.current === me && setActive((n) => n - 1))
		}
	}

	const live = active > 0
	const traces = runs.filter((r) => r.trace)

	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-4">
				<CardTitle className="mb-1 flex items-center gap-2">
					<RouteIcon className="size-5 text-muted-foreground" />
					<Trans>Traceroute</Trans>
				</CardTitle>
				<CardDescription>
					<Trans>The way from an agent to up to {MAX_TARGETS} targets, separated by commas. It goes on until you stop it.</Trans>
					{canEdit && (
						<>
							{" "}
							<Link href={getPagePath($router, "settings", { name: "network-tools" })} className="underline underline-offset-2">
								<Trans>Default targets</Trans>
							</Link>
						</>
					)}
				</CardDescription>
			</CardHeader>
			<form
				className="flex flex-wrap items-center gap-2 mb-4"
				onSubmit={(e) => {
					e.preventDefault()
					start()
				}}
			>
				<Input
					className="h-9 flex-1 min-w-56"
					placeholder="8.8.8.8, 1.1.1.1, www.example.com"
					aria-label={t`Targets`}
					value={text}
					onChange={(e) => setText(e.target.value)}
					autoFocus
					spellCheck={false}
					autoCapitalize="none"
				/>
				<AgentSelect agents={agents} system={system} setChosen={setChosen} />
				<Select value={protocol} onValueChange={(v) => setProtocol(v as Protocol)}>
					<SelectTrigger className="h-9 w-24" aria-label={t`Protocol`}>
						<SelectValue />
					</SelectTrigger>
					<SelectContent>
						<SelectItem value="icmp">ICMP</SelectItem>
						<SelectItem value="udp">UDP</SelectItem>
						<SelectItem value="tcp">TCP</SelectItem>
					</SelectContent>
				</Select>
				{protocol !== "icmp" && (
					<Input
						className="h-9 w-24"
						type="number"
						min={1}
						max={65535}
						placeholder={t`Port 80`}
						aria-label={t`Port`}
						value={port}
						onChange={(e) => setPort(e.target.value)}
					/>
				)}
				<Button type="submit" className="h-9" disabled={isReadOnlyUser()}>
					<PlayIcon className="size-4 me-1.5" />
					<Trans>Trace</Trans>
				</Button>
				{live && (
					<Button type="button" variant="outline" className="h-9" onClick={stop}>
						<SquareIcon className="size-3.5 me-1.5" />
						<Trans>Stop</Trans>
					</Button>
				)}
			</form>
			{problem && <p className="text-sm text-red-600 dark:text-red-400 mb-3">{problem}</p>}

			{runs.length > 0 && (
				<div className="grid gap-4">
					<div className={cn("grid gap-3", runs.length > 1 && "md:grid-cols-2", runs.length > 2 && "lg:grid-cols-3")}>
						{runs.map((r, i) => (
							<TargetLine key={r.target} run={r} color={COLORS[i]} live={live} />
						))}
					</div>
					{traces.length > 0 && (
						<>
							<Picture runs={runs} agent={systems[from]?.name ?? ""} known={known} live={live} />
							<Matrix runs={runs} known={known} />
						</>
					)}
				</div>
			)}
		</Card>
	)
}

/** a target and how it is doing */
function TargetLine({ run, color, live }: { run: Run; color: string; live: boolean }) {
	const { trace, error, away } = run
	const hops = trace ? shownHops(trace) : []
	const last = hops[hops.length - 1]
	const end = [...hops].reverse().find((h) => h.recv)?.hosts[0]?.ip
	return (
		<div className="flex items-start gap-2 text-sm min-w-0">
			<span className="w-4 h-1 rounded-full shrink-0 mt-2" style={{ background: color }} />
			<div className="min-w-0">
				<div className="font-medium truncate">
					{run.target}
					{trace && trace.ip !== run.target && <span className="font-normal text-muted-foreground"> · {trace.ip}</span>}
				</div>
				<div className="text-xs text-muted-foreground tabular-nums">
					{trace ? (
						trace.reached ? (
							<>
								<Trans>{hops.length} hops</Trans> · {formatMs(last.avg)} ms ·{" "}
								<span className={cn(lossOf(last) >= 10 ? "text-red-600 dark:text-red-400" : lossOf(last) > 0 && "text-amber-600 dark:text-amber-400")}>
									<Trans>{lossOf(last).toFixed(0)}% loss</Trans>
								</span>{" "}
								· <Trans>{last.sent} probes</Trans>
							</>
						) : (
							<span className="text-red-600 dark:text-red-400">
								{end ? <Trans>The target doesn't answer. The last that did is {end}.</Trans> : <Trans>Nothing answers</Trans>}
							</span>
						)
					) : error ? null : live ? (
						<span className="flex items-center gap-1.5">
							<LoaderCircleIcon className="size-3 animate-spin" />
							<Trans>Tracing...</Trans>
						</span>
					) : (
						<Trans>Stopped</Trans>
					)}
				</div>
				{away && (
					<div className="text-xs text-amber-600 dark:text-amber-400 flex items-center gap-1">
						<TriangleAlertIcon className="size-3.5 shrink-0" />
						{live ? <Trans>The hub can't be reached, trying again...</Trans> : <Trans>The hub couldn't be reached</Trans>}
					</div>
				)}
				{error && (
					<div className="text-xs text-red-600 dark:text-red-400 flex items-start gap-1">
						<TriangleAlertIcon className="size-3.5 shrink-0" />
						<span className="break-words min-w-0">{error}</span>
					</div>
				)}
			</div>
			{live && trace && !away && <Songololo color={color} />}
		</div>
	)
}

/** a column is as wide as there is room for, within these */
const COL_MAX = 122
const COL_MIN = 76
const LANE = 88
const TOP = 34
/** the room for a wire from the agent straight to a target */
const RAIL = 26
/** for the name of a target, right of it (w-56) */
const NAME = 200

/** the traces as one tree, from the agent on the left to the targets */
function Picture({ runs, agent, known, live }: { runs: Run[]; agent: string; known: Record<string, Known>; live: boolean }) {
	const { traces, index } = useMemo(() => {
		const index = runs.map((_, i) => i).filter((i) => runs[i].trace)
		return { index, traces: index.map((i) => runs[i].trace as Trace) }
	}, [runs])
	const graph = useMemo(() => traceGraph(traces), [traces])
	const rails = useMemo(() => traceRails(graph, traces), [graph, traces])
	const above = rails.filter((r) => r.top).length * RAIL
	const below = rails.filter((r) => !r.top).length * RAIL
	const box = useRef<HTMLDivElement>(null)
	const [room, setRoom] = useState(0)
	useEffect(() => {
		const el = box.current
		if (!el) return
		const o = new ResizeObserver(() => setRoom(el.clientWidth))
		o.observe(el)
		return () => o.disconnect()
	}, [])
	const col = Math.min(COL_MAX, Math.max(COL_MIN, Math.floor((room - NAME) / graph.cols)))
	const at = useMemo(() => new Map(graph.nodes.map((n) => [n.key, { x: n.col * col + col / 2, y: n.y * LANE + TOP + above }])), [graph, col, above])
	// side by side where traces share the way
	const shared = useMemo(() => {
		const m = new Map<string, number[]>()
		for (const e of graph.edges) m.set(`${e.from}>${e.to}`, [...(m.get(`${e.from}>${e.to}`) ?? []), e.trace])
		return m
	}, [graph])
	const width = graph.cols * col + NAME
	const height = (graph.lanes - 1) * LANE + TOP + 54 + above + below
	return (
		<div ref={box} className="border rounded-md overflow-x-auto py-2">
			<div className="relative mx-auto" style={{ width, height }}>
				<svg width={width} height={height} className="absolute inset-0" aria-hidden>
					{/* from the agent straight to each target: how long the whole way takes */}
					{rails.map((r) => {
						const a = at.get("agent")
						const b = at.get(r.to)
						if (!a || !b) return null
						const y = r.top ? (r.row + 0.5) * RAIL : height - (r.row + 0.5) * RAIL
						const x = a.x - (r.side - 0.5) * 5
						const turn = (from: number) => (y < from ? 10 : -10)
						// between the columns when there are other hops above or below the target
						const down = r.around ? b.x - col / 2 : b.x
						const end = r.around ? `V${b.y - turn(b.y)} Q${down},${b.y} ${down + 10},${b.y} H${b.x}` : `V${b.y}`
						const d = `M${x},${a.y} V${y + turn(a.y)} Q${x},${y} ${x + 10},${y} H${down - 10} Q${down},${y} ${down},${y + turn(b.y)} ${end}`
						return (
							<g key={r.trace} fill="none" stroke={COLORS[index[r.trace]]} strokeLinecap="round">
								<path d={d} strokeWidth={1.5} opacity={0.4} />
								{live && <path d={d} strokeWidth={1.5} strokeDasharray="3 25" className="trace-flow" />}
							</g>
						)
					})}
					{graph.edges.map((e) => {
						const a = at.get(e.from)
						const b = at.get(e.to)
						if (!a || !b) return null
						const beside = shared.get(`${e.from}>${e.to}`) ?? []
						const off = (beside.indexOf(e.trace) - (beside.length - 1) / 2) * 4
						const mid = (a.x + b.x) / 2
						const d = `M${a.x},${a.y + off} C${mid},${a.y + off} ${mid},${b.y + off} ${b.x},${b.y + off}`
						const dead = graph.nodes.find((n) => n.key === e.to)?.missing
						return (
							<g key={`${e.trace}|${e.to}`} fill="none" stroke={COLORS[index[e.trace]]} strokeLinecap="round">
								<path d={d} strokeWidth={2.5} opacity={dead ? 0.35 : 0.45} strokeDasharray={dead ? "2 6" : undefined} />
								{live && !dead && <path d={d} strokeWidth={2.5} strokeDasharray="6 22" className="trace-flow" />}
							</g>
						)
					})}
				</svg>
				{rails.map((r) => {
					const a = at.get("agent")?.x ?? 0
					const b = at.get(r.to)?.x ?? 0
					const color = COLORS[index[r.trace]]
					const t_ = traces[r.trace]
					const hops = shownHops(t_)
					const last = [...hops].reverse().find((h) => h.recv) ?? hops[hops.length - 1]
					const [name, avg, best, worst] = [t_.target, formatMs(last.avg), formatMs(last.best), formatMs(last.worst)]
					return (
						<div
							key={r.trace}
							className="absolute z-10 -translate-x-1/2 -translate-y-1/2 whitespace-nowrap rounded-full border bg-card px-2 text-xs leading-5 tabular-nums cursor-default"
							style={{ left: (a + b) / 2, top: r.top ? (r.row + 0.5) * RAIL : height - (r.row + 0.5) * RAIL, borderColor: color }}
							title={
								t_.reached
									? t`The whole way to ${name} and back: ${avg} ms on average, ${best} to ${worst}`
									: t`${name} doesn't answer. Up to hop ${last.ttl}, the last that does, and back: ${avg} ms on average, ${best} to ${worst}`
							}
						>
							<span className="font-semibold">{avg} ms</span>
							{!t_.reached && (
								<span>
									{" "}
									<Trans>to hop {last.ttl}</Trans>
								</span>
							)}
							{traces.length > 1 && <span className="text-muted-foreground"> {t_.target.length > 24 ? `${t_.target.slice(0, 23)}…` : t_.target}</span>}
						</div>
					)
				})}
				{graph.nodes.map((n) => {
					const p = at.get(n.key)
					return (
						<div key={n.key} className="absolute" style={{ left: (p?.x ?? 0) - col / 2, top: (p?.y ?? 0) - TOP, width: col }}>
							<PictureNode node={n} traces={traces} colors={index.map((i) => COLORS[i])} agent={agent} known={known} />
						</div>
					)
				})}
			</div>
		</div>
	)
}

function PictureNode({ node, traces, colors, agent, known }: { node: GraphNode; traces: Trace[]; colors: string[]; agent: string; known: Record<string, Known> }) {
	if (node.key === "agent") {
		return (
			<NodeShell
				dot={
					<span className="size-8 rounded-full border-2 border-foreground/60 bg-card grid place-items-center">
						<ServerIcon className="size-4" />
					</span>
				}
				title={agent}
			/>
		)
	}
	if (node.missing) {
		return (
			<NodeShell
				dot={
					<span className="size-6 rounded-full border-2 border-red-500 bg-card grid place-items-center text-red-500">
						<XIcon className="size-3.5" />
					</span>
				}
				title={traces[node.via[0].trace].target}
				beside
				sub={t`no answer`}
			/>
		)
	}
	const via = node.via.map((v) => {
		const hops = shownHops(traces[v.trace])
		return { ...v, h: hops[v.hop], health: healthOf(hops, v.hop) }
	})
	const answered = via.filter((v) => v.h.recv)
	const worst = (["bad", "warn", "good", "unknown"] as const).find((s) => via.some((v) => v.health === s)) ?? "unknown"
	const host = via[0].h.hosts[0]
	const k = node.ip ? known[node.ip] : undefined
	const others = new Set(via.flatMap((v) => v.h.hosts.map((x) => x.ip))).size - 1
	const avg = answered.reduce((sum, v) => sum + v.h.avg, 0) / (answered.length || 1)
	const target = via.find((v) => traces[v.trace].ip === node.ip)
	// a target goes by what was typed
	const name = node.ip ? k?.name || (target ? traces[target.trace].target : host?.name) : ""
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<div className="cursor-default">
					<NodeShell
						above={node.ip ? `${formatMs(avg)} ms` : String(node.col)}
						dot={
							<span
								className={cn(
									"rounded-full ring-4 ring-card grid place-items-center text-[0.6rem] font-semibold text-white tabular-nums",
									target ? "size-7" : "size-5",
									HEALTH[worst]
								)}
							>
								{node.ip ? node.col : <GhostIcon className="size-3.5" />}
							</span>
						}
						title={name || node.ip || t`Ghosting`}
						sub={name && name !== node.ip ? node.ip : ""}
						beside={!!target}
						extra={others > 0 ? `+${others}` : ""}
						faint={!node.ip}
					/>
				</div>
			</TooltipTrigger>
			<TooltipContent className="max-w-96">
				<div className="grid gap-1.5">
					{node.ip ? <Hosts hop={via[0].h} known={known} /> : <Trans>This hop is ghosting us: it passes the probes on but never answers.</Trans>}
					{answered.map((v) => (
						<div key={v.trace} className="flex items-start gap-2 text-xs tabular-nums">
							<span className="w-3 h-1 rounded-full shrink-0 mt-1.5" style={{ background: colors[v.trace] }} />
							<Numbers hop={v.h} health={v.health} />
						</div>
					))}
				</div>
			</TooltipContent>
		</Tooltip>
	)
}

function NodeShell({ above, dot, title, sub, extra, faint, beside }: { above?: string; dot: ReactNode; title: string; sub?: string; extra?: string; faint?: boolean; beside?: boolean }) {
	return (
		<div className="relative flex flex-col items-center text-center px-1">
			<div className="h-4 text-[0.65rem] leading-4 tabular-nums text-muted-foreground">{above}</div>
			<div className="h-9 grid place-items-center relative">
				{dot}
				{extra && <span className="absolute -top-0.5 start-full text-[0.6rem] text-muted-foreground">{extra}</span>}
			</div>
			{/* a target has room on its right, where names are long */}
			<div className={cn(beside ? "absolute top-4 h-9 left-[calc(50%+1.4rem)] w-56 text-start flex flex-col justify-center" : "w-full")}>
				<div className={cn("truncate text-xs leading-4", faint ? "text-muted-foreground" : "font-medium")}>{title}</div>
				{sub && <div className="truncate text-[0.65rem] leading-4 text-muted-foreground tabular-nums">{sub}</div>}
			</div>
		</div>
	)
}

/** every address that answered at a hop */
function Hosts({ hop, known }: { hop: Hop; known: Record<string, Known> }) {
	const systems = useStore($allSystemsById)
	const asns = useStore($asn)
	return (
		<div className="grid gap-0.5">
			{hop.hosts.map((x) => {
				const k = known[x.ip]
				const net = asns[x.ip]
				return (
					<div key={x.ip}>
						<div className="font-medium">
							{[k?.name, x.ip].filter(Boolean).join(" · ")}
							{x.name && <span className="font-normal text-muted-foreground"> · {x.name}</span>}
						</div>
						{net && <div className="text-xs">{[`AS${net.asn}`, net.name, net.prefix, net.via === "exchange" ? t`a port on an internet exchange` : net.via && t`going by its name`].filter(Boolean).join(" · ")}</div>}
						{k && <div className="text-xs text-muted-foreground">{t`Known from ${systems[k.system]?.name ?? ""}`}</div>}
					</div>
				)
			})}
		</div>
	)
}

function Numbers({ hop, health }: { hop: Hop; health: Health }) {
	const loss = lossOf(hop)
	return (
		<span>
			<Trans>
				{formatMs(hop.avg)} ms on average, {formatMs(hop.best)} to {formatMs(hop.worst)} · {loss.toFixed(0)}% loss ({hop.recv} of {hop.sent})
			</Trans>
			{hop.jitterOf > 1 && (
				<>
					{" · "}
					<Trans>jitter {formatMs(hop.jitter)} ms</Trans>
				</>
			)}
			{loss > 0 && health === "good" && (
				<>
					<br />
					<Trans>It answers some of the probes only; nothing is lost behind it.</Trans>
				</>
			)}
		</span>
	)
}

/** hop by hop, a column per target */
function Matrix({ runs, known }: { runs: Run[]; known: Record<string, Known> }) {
	const columns = runs.map((r) => (r.trace ? shownHops(r.trace) : []))
	const rows = Math.max(...columns.map((c) => c.length))
	return (
		<div className="border rounded-md overflow-x-auto">
			<table className="w-full text-sm">
				<thead>
					<tr className="border-b-2 text-left text-muted-foreground">
						<th className="px-3 py-2 font-medium w-12">
							<Trans>Hop</Trans>
						</th>
						{runs.map((r, i) => (
							<th key={r.target} className="px-3 py-2 font-medium min-w-72">
								<span className="inline-block w-3 h-1 rounded-full me-2 align-middle" style={{ background: COLORS[i] }} />
								{r.target}
							</th>
						))}
					</tr>
				</thead>
				<tbody>
					{Array.from({ length: rows }, (_, i) => (
						<tr key={i} className="border-b last:border-0">
							<td className="px-3 py-1.5 text-muted-foreground tabular-nums">{i + 1}</td>
							{columns.map((hops, k) => (
								<td key={runs[k].target} className="px-3 py-1.5">
									{hops[i] && <MatrixCell hops={hops} i={i} known={known} color={COLORS[k]} />}
								</td>
							))}
						</tr>
					))}
				</tbody>
			</table>
		</div>
	)
}

function MatrixCell({ hops, i, known, color }: { hops: Hop[]; i: number; known: Record<string, Known>; color: string }) {
	const asns = useStore($asn)
	const h = hops[i]
	const health = healthOf(hops, i)
	const host = h.hosts[0]
	const dot = <span className={cn("size-2 rounded-full shrink-0", HEALTH[health])} />
	if (!h.recv || !host) {
		return (
			<div className="flex items-center gap-1.5 -ms-1 text-muted-foreground">
				<GhostIcon className="size-4 shrink-0" />
				<Trans>Ghosting</Trans>
			</div>
		)
	}
	const k = known[host.ip]
	const net = asns[host.ip]
	const name = k?.name || host.name
	const loss = lossOf(h)
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<div className="flex items-center gap-2 cursor-default">
					{dot}
					{k?.type && (
						<span className="pointer-events-none shrink-0">
							<DeviceTypeIcon type={k.type} />
						</span>
					)}
					{net && <NetIcon net={net} />}
					<div className="min-w-0 flex-1 leading-tight">
						<div className="truncate max-w-64">{name || host.ip}</div>
						{(name || net) && (
							<div className="text-xs text-muted-foreground tabular-nums truncate max-w-64">
								{name && host.ip}
								{net && (
									<>
										{name && " · "}
										AS{net.asn}
									</>
								)}
							</div>
						)}
					</div>
					<Spark series={h.series} color={color} />
					<div className="text-right tabular-nums leading-tight w-20 shrink-0">
						<div>{formatMs(h.avg)} ms</div>
						<div
							className={cn(
								"text-xs",
								health === "bad" ? "text-red-600 dark:text-red-400" : health === "warn" ? "text-amber-600 dark:text-amber-400" : "text-muted-foreground"
							)}
						>
							<Trans>{loss.toFixed(0)}% loss</Trans>
						</div>
					</div>
				</div>
			</TooltipTrigger>
			<TooltipContent className="max-w-96">
				<div className="grid gap-1 text-xs tabular-nums">
					<Hosts hop={h} known={known} />
					<Numbers hop={h} health={health} />
				</div>
			</TooltipContent>
		</Tooltip>
	)
}

/** "SEACOM-AS, MU" is "SEACOM" */
const netName = (net: Asn) => (net.name ?? "").replace(/,\s*[A-Z]{2}$/, "").split(/\s+-\s+|\s/)[0].replace(/[-_](AS|ASN|NET|AP)(\d*)$/i, "") || `AS${net.asn}`

/** the logo of a network: your own from the vendor-icons folder, the one the hub found, or a magnifying glass */
function NetIcon({ net }: { net: Asn }) {
	const icons = useVendorIcons()
	const [broken, setBroken] = useState("")
	const name = netName(net)
	const title = [`AS${net.asn}`, net.name].filter(Boolean).join(" · ")
	const own = icons[`as${net.asn}`] ?? icons[vendorSlug(name)]
	const src = own ? `/api/beszel/vendor-icon/${own}` : net.icon ? `/api/beszel/asn-icon/${net.icon}` : ""
	return (
		<span className="inline-flex w-6 shrink-0 justify-center" title={title}>
			{src && broken !== src ? (
				<span className="inline-flex size-5.5 items-center justify-center overflow-hidden rounded-[5px] bg-white p-px ring-1 ring-black/5">
					<img src={pb.buildURL(src)} alt="" className="max-h-full max-w-full object-contain" onError={() => setBroken(src)} loading="lazy" />
				</span>
			) : (
				<span className="text-base leading-none">🔍</span>
			)}
		</span>
	)
}

/** the average of each report; a gap where every probe was lost */
function Spark({ series, color, w = 72, h = 22 }: { series: (number | null)[]; color: string; w?: number; h?: number }) {
	if (series.length < 2) return <span style={{ width: w }} className="shrink-0" />
	const max = Math.max(...series.map((v) => v ?? 0)) || 1
	const lines: string[][] = [[]]
	for (const [i, v] of series.entries()) {
		if (v === null) lines.push([])
		else lines[lines.length - 1].push(`${((i / (series.length - 1)) * (w - 4) + 2).toFixed(1)},${(h - 3 - (v / max) * (h - 6)).toFixed(1)}`)
	}
	return (
		<svg width={w} height={h} className="shrink-0" aria-hidden>
			{lines.map((p, i) =>
				p.length === 1 ? (
					<circle key={i} cx={p[0].split(",")[0]} cy={p[0].split(",")[1]} r={1.2} fill={color} />
				) : (
					<polyline key={i} points={p.join(" ")} fill="none" stroke={color} strokeWidth={1.4} strokeLinejoin="round" strokeLinecap="round" />
				)
			)}
		</svg>
	)
}
