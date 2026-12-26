import { Trans, useLingui } from "@lingui/react/macro"
import { ArrowDownIcon, ArrowUpIcon, GaugeIcon, LoaderCircleIcon, PlayIcon, SquareIcon } from "lucide-react"
import { useEffect, useRef, useState } from "react"
import { AgentSelect, useAgent } from "@/components/tools/agent-select"
import { type PerfHistory, PerfHistoryTable } from "@/components/tools/perf-history"
import { Songololo } from "@/components/tools/songololo"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { isReadOnlyUser, pb } from "@/lib/api"
import { type IperfResult, openSocket } from "@/lib/iperf3"
import type { WorkerJob, WorkerNews } from "@/lib/iperf3-worker"
import { chartPath, gaugeShare, mbpsOf, niceMax, type Point, pushPoint, rateText } from "@/lib/perf"
import { cn } from "@/lib/utils"

/**
 * The throughput between this browser and an agent (fork addition): the agent runs an iperf3
 * server (agent/netperf.go), and lib/iperf3.ts is the client.
 */

interface PerfSession {
	id: string
	token: string
	port: number
	addrs: string[]
}
type Direction = "down" | "up"
interface Side {
	points: Point[]
	result?: IperfResult
}
interface Run {
	agent: string
	/** how the browser reaches the agent; "" by way of the hub */
	direct?: string
	busy: "start" | Direction | ""
	down: Side
	up: Side
}

/** one direction, in a worker */
function measure(job: WorkerJob, onProgress: (p: { bytes: number; at: number }) => void, signal: AbortSignal): Promise<IperfResult> {
	return new Promise((resolve, reject) => {
		const worker = new Worker(new URL("../../lib/iperf3-worker.ts", import.meta.url), { type: "module" })
		const end = () => {
			signal.removeEventListener("abort", stopped)
			worker.terminate() // closes its connections too
		}
		const stopped = () => {
			end()
			reject(new Error("stopped"))
		}
		signal.addEventListener("abort", stopped)
		worker.onmessage = ({ data }: MessageEvent<WorkerNews>) => {
			if ("at" in data) return onProgress(data)
			end()
			if ("result" in data) resolve(data.result)
			else reject(new Error(data.error))
		}
		worker.onerror = (e) => {
			end()
			reject(new Error(e.message || "the browser couldn't start the test"))
		}
		worker.postMessage(job)
	})
}

const COLOR: Record<Direction, string> = { down: "var(--chart-1)", up: "var(--chart-2)" }
const empty = (): Side => ({ points: [] })

export function PerfTool() {
	const { t } = useLingui()
	const { agents, systems, system, setChosen } = useAgent()
	const [streams, setStreams] = useState("4")
	const [seconds, setSeconds] = useState("10")
	const [run, setRun] = useState<Run | null>(null)
	const [problem, setProblem] = useState("")
	const [history, setHistory] = useState<PerfHistory | null>(null)
	const current = useRef<AbortController | null>(null)
	useEffect(() => {
		pb.send<PerfHistory>("/api/beszel/tools/perf/results", { requestKey: null })
			.then(setHistory)
			.catch(() => {})
	}, [])

	// leaving the page stops it
	useEffect(() => () => current.current?.abort(), [])

	async function start() {
		current.current?.abort()
		if (!system) return setProblem(t`There is no agent to test with.`)
		const abort = new AbortController()
		current.current = abort
		const change = (f: (r: Run) => Run) => !abort.signal.aborted && setRun((r) => r && f(r))
		setProblem("")
		setRun({ agent: systems[system]?.name ?? "", busy: "start", down: empty(), up: empty() })
		const send = (op: string, id = "") =>
			pb.send<PerfSession>("/api/beszel/tools/perf", { method: "POST", body: { system, op, id }, requestKey: null })
		let session: PerfSession | undefined
		try {
			session = await send("start")
			if (abort.signal.aborted) return
			const { url, direct } = await findWay(session)
			change((r) => ({ ...r, direct }))
			const bps = { down: 0, up: 0 }
			for (const side of ["down", "up"] as const) {
				if (abort.signal.aborted) return
				change((r) => ({ ...r, busy: side }))
				const result = await measure(
					{ url, seconds: Number(seconds), streams: Number(streams), reverse: side === "down" },
					(point) => change((r) => ({ ...r, [side]: { ...r[side], points: pushPoint(r[side].points, point) } })),
					abort.signal
				)
				change((r) => ({ ...r, [side]: { ...r[side], result } }))
				bps[side] = Math.round(mbpsOf(result.bytes, result.seconds) * 1e6)
				await new Promise((r) => setTimeout(r, 400)) // the server gets ready for the next one
			}
			if (abort.signal.aborted) return
			const body = { test: session.id, system, direct: !!direct, streams: Number(streams), seconds: Number(seconds), ...bps }
			await pb
				.send<PerfHistory>("/api/beszel/tools/perf/results", { method: "POST", body, requestKey: null })
				.then(setHistory)
				.catch(() => {}) // the result is on the page all the same
		} catch (e) {
			if (!abort.signal.aborted) {
				const x = e as { status?: number; response?: { message?: string }; message?: string }
				setProblem(x.response?.message || (x.status === 0 ? t`The hub can't be reached` : x.message) || String(e))
			}
		} finally {
			if (session)
				send("stop", session.id).catch((e: { response?: { message?: string } }) => {
					// the agent checks that iperf3 is gone
					if (e.response?.message?.includes("still running")) setProblem(e.response.message)
				})
			if (current.current === abort) {
				current.current = null
				setRun((r) => r && { ...r, busy: "" })
			}
		}
	}

	const live = !!run?.busy
	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-4">
				<CardTitle className="mb-1 flex items-center gap-2">
					<GaugeIcon className="size-5 text-muted-foreground" />
					<Trans>Performance</Trans>
				</CardTitle>
				<CardDescription>
					<Trans>The throughput between this browser and an agent, with an iperf3 server that the agent runs for the time of the test.</Trans>
				</CardDescription>
			</CardHeader>
			<form
				className="flex flex-wrap items-center gap-2 mb-4"
				onSubmit={(e) => {
					e.preventDefault()
					start()
				}}
			>
				<AgentSelect agents={agents} system={system} setChosen={setChosen} />
				<Choice label={t`Streams`} value={streams} set={setStreams} options={{ "1": t`1 stream`, "4": t`4 streams`, "8": t`8 streams` }} />
				<Choice
					label={t`Duration`}
					value={seconds}
					set={setSeconds}
					options={{ "5": t`2 × 5 seconds`, "10": t`2 × 10 seconds`, "30": t`2 × 30 seconds` }}
				/>
				<Button type="submit" className="h-9" disabled={isReadOnlyUser() || live}>
					<PlayIcon className="size-4 me-1.5" />
					<Trans>Start</Trans>
				</Button>
				{live && (
					<Button type="button" variant="outline" className="h-9" onClick={() => current.current?.abort()}>
						<SquareIcon className="size-3.5 me-1.5" />
						<Trans>Stop</Trans>
					</Button>
				)}
			</form>
			{problem && <p className="text-sm text-red-600 dark:text-red-400 mb-3">{problem}</p>}
			{run && <PerfView run={run} seconds={Number(seconds)} />}
			{history && <PerfHistoryTable history={history} />}
		</Card>
	)

	/** straight to the agent when that works, else by way of the hub */
	async function findWay(s: PerfSession): Promise<{ url: string; direct: string }> {
		const secure = window.location.protocol === "https:"
		if (s.port && !secure) {
			// an agent that reaches the hub over the loopback runs beside it
			const hosts = [...new Set(s.addrs.map((a) => (a.startsWith("127.") || a === "::1" ? window.location.hostname : a)))]
			const tries = hosts.map(async (h) => {
				const url = `ws://${h.includes(":") ? `[${h}]` : h}:${s.port}/${s.token}`
				const ws = await openSocket(url, 2500)
				ws.close()
				return { url, direct: h }
			})
			const way = await Promise.any(tries).catch(() => undefined)
			if (way) return way
		}
		const url = new URL(pb.buildURL("/api/beszel/tools/perf/ws"), window.location.href)
		url.protocol = url.protocol === "https:" ? "wss:" : "ws:"
		url.search = new URLSearchParams({ id: s.id, token: s.token }).toString()
		return { url: url.href, direct: "" }
	}
}

function Choice({ label, value, set, options }: { label: string; value: string; set: (v: string) => void; options: Record<string, string> }) {
	return (
		<Select value={value} onValueChange={set}>
			<SelectTrigger className="h-9 w-40" aria-label={label}>
				<SelectValue />
			</SelectTrigger>
			<SelectContent>
				{Object.entries(options).map(([v, text]) => (
					<SelectItem key={v} value={v}>
						{text}
					</SelectItem>
				))}
			</SelectContent>
		</Select>
	)
}

function PerfView({ run, seconds }: { run: Run; seconds: number }) {
	const max = niceMax(Math.max(...run.down.points.map((p) => p.mbps ?? 0), ...run.up.points.map((p) => p.mbps ?? 0), 0))
	return (
		<div className="grid gap-4">
			<div className="text-sm text-muted-foreground min-h-9 flex items-center gap-2">
				{run.busy === "start" && <LoaderCircleIcon className="size-4 animate-spin" />}
				{run.direct === undefined ? (
					run.busy ? (
						<Trans>Starting iperf3 on {run.agent}...</Trans>
					) : null
				) : run.direct ? (
					<Trans>
						Straight from this browser to {run.agent} at {run.direct}
					</Trans>
				) : (
					<Trans>By way of the hub, as this browser can't connect to {run.agent} itself: it measures both parts of the way</Trans>
				)}
				{(run.busy === "down" || run.busy === "up") && <Songololo color={COLOR[run.busy]} />}
			</div>
			<div className="grid gap-4 lg:grid-cols-[30rem_1fr] items-center">
				<div className="grid grid-cols-2 gap-4">
					<Gauge side={run.down} direction="down" active={run.busy === "down"} />
					<Gauge side={run.up} direction="up" active={run.busy === "up"} />
				</div>
				<Chart run={run} max={max} seconds={seconds} />
			</div>
		</div>
	)
}

/** a half circle on a logarithmic scale, 1 Mbps to 10 Gbps */
function Gauge({ side, direction, active }: { side: Side; direction: Direction; active: boolean }) {
	const now = side.points[side.points.length - 1]?.mbps
	const mbps = side.result ? mbpsOf(side.result.bytes, side.result.seconds) : now
	const share = gaugeShare(mbps ?? 0)
	const length = Math.PI * 80
	const Icon = direction === "down" ? ArrowDownIcon : ArrowUpIcon
	const text = mbps === undefined ? undefined : rateText(mbps)
	return (
		<div className={cn("mx-auto w-full max-w-68 transition-opacity", !active && mbps === undefined && "opacity-50")}>
			<svg viewBox="0 0 200 118" className="w-full" aria-hidden>
				<path d="M20,104 A80,80 0 0 1 180,104" fill="none" strokeWidth={13} strokeLinecap="round" className="stroke-muted" />
				<path
					d="M20,104 A80,80 0 0 1 180,104"
					fill="none"
					stroke={COLOR[direction]}
					strokeWidth={13}
					strokeLinecap="round"
					strokeDasharray={`${share * length} ${length}`}
					opacity={share ? 1 : 0}
					style={{ transition: "stroke-dasharray 0.25s linear" }}
				/>
				{[1, 10, 100, 1000, 10_000].map((v) => {
					const a = Math.PI * (1 - gaugeShare(v))
					return (
						<text
							key={v}
							x={100 + Math.cos(a) * 62}
							y={106 - Math.sin(a) * 62}
							textAnchor="middle"
							className="fill-muted-foreground"
							style={{ fontSize: 8 }}
						>
							{v < 1000 ? v : `${v / 1000}G`}
						</text>
					)
				})}
			</svg>
			<div className="text-center -mt-12">
				<div className="text-3xl font-bold tabular-nums leading-none" style={{ color: COLOR[direction] }}>
					{text?.value ?? "0"}
					<span className="text-sm font-normal text-muted-foreground ms-1">{text?.unit ?? "Mbps"}</span>
				</div>
				<div className="text-xs text-muted-foreground mt-5 flex items-center justify-center gap-1">
					<Icon className="size-3" />
					{direction === "down" ? <Trans>Download from the agent</Trans> : <Trans>Upload to the agent</Trans>}
				</div>
				<div className="text-xs text-muted-foreground h-4 tabular-nums">
					{side.result && (
						<Trans>
							{(side.result.bytes / 1e6).toFixed(0)} MB in {side.result.seconds.toFixed(1)} s
						</Trans>
					)}
				</div>
			</div>
		</div>
	)
}

const W = 640
const H = 200
const LEFT = 54

/** both directions over the seconds of their test */
function Chart({ run, max, seconds }: { run: Run; max: number; seconds: number }) {
	const x = (s: number) => LEFT + (Math.min(s, seconds) / seconds) * (W - LEFT - 6)
	const y = (v: number) => H - 20 - (v / max) * (H - 32)
	return (
		<svg viewBox={`0 0 ${W} ${H}`} className="w-full" aria-hidden>
			{[0, 0.25, 0.5, 0.75, 1].map((s) => {
				const text = rateText(max * s)
				return (
					<g key={s}>
						<line x1={LEFT} x2={W - 6} y1={y(max * s)} y2={y(max * s)} className="stroke-border" strokeDasharray={s ? "3 3" : undefined} />
						<text x={LEFT - 6} y={y(max * s) + 3} textAnchor="end" className="fill-muted-foreground" style={{ fontSize: 9 }}>
							{s ? `${text.value} ${text.unit}` : 0}
						</text>
					</g>
				)
			})}
			{[0, 0.2, 0.4, 0.6, 0.8, 1].map((s) => (
				<text key={s} x={x(s * seconds)} y={H - 5} textAnchor={s === 1 ? "end" : "middle"} className="fill-muted-foreground" style={{ fontSize: 9 }}>
					{s * seconds}s
				</text>
			))}
			{(["down", "up"] as const).map((d) => {
				const { line, area } = chartPath(run[d].points, x, y)
				return (
					line && (
						<g key={d}>
							<path d={area} fill={COLOR[d]} opacity={0.13} />
							<path d={line} fill="none" stroke={COLOR[d]} strokeWidth={2} strokeLinejoin="round" />
						</g>
					)
				)
			})}
		</svg>
	)
}
