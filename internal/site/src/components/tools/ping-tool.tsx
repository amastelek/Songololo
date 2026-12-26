import { Trans, useLingui } from "@lingui/react/macro"
import { ActivityIcon, BombIcon, LoaderCircleIcon, PauseIcon, PlayIcon, SquareIcon, TriangleAlertIcon } from "lucide-react"
import { memo, type ReactNode, useEffect, useMemo, useRef, useState } from "react"
import { getPagePath } from "@nanostores/router"
import { $router, Link } from "@/components/router"
import { AgentSelect, useAgent } from "@/components/tools/agent-select"
import { Songololo } from "@/components/tools/songololo"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { isReadOnlyUser, pb } from "@/lib/api"
import { formatMs } from "@/lib/nettrace"
import { bandOf, baseline, colorOf, DEFAULT_LEVELS, LEARN, levelsFor, MAX_PINGS, type PingLevels, pingStats } from "@/lib/ping"
import { cn } from "@/lib/utils"

/** A continuous ping in the manner of prettyping (fork addition), run by an agent (agent/netping.go). */

interface PingResponse {
	id: string
	ip: string
	results: number[]
	running: boolean
	gone?: boolean
}
interface Run {
	target: string
	system: string
	agent: string
	ip: string
	results: number[]
	running: boolean
	/** it can go on from here */
	paused?: boolean
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))
const ms = (us: number) => formatMs(us / 1000)

export function PingTool() {
	const { t } = useLingui()
	const { agents, systems, system, setChosen } = useAgent()
	const [text, setText] = useState("")
	const [run, setRun] = useState<Run | null>(null)
	const [problem, setProblem] = useState("")
	const [away, setAway] = useState(false)
	const [starting, setStarting] = useState(false)
	const [levels, setLevels] = useState(DEFAULT_LEVELS)
	const [canEdit, setCanEdit] = useState(false)
	useEffect(() => {
		pb.send<{ ping: PingLevels; canEdit: boolean }>("/api/beszel/tools/settings", { requestKey: null })
			.then((st) => {
				setLevels(st.ping)
				setCanEdit(st.canEdit)
			})
			.catch(() => {}) // the defaults will do
	}, [])
	const session = useRef(0)
	const current = useRef<{ system: string; id: string } | null>(null)
	/** how many results of the agent's ping are here */
	const have = useRef(0)

	const send = (body: Record<string, unknown>) => pb.send<PingResponse>("/api/beszel/tools/ping", { method: "POST", body, requestKey: null })

	/** the agent stops at once; without this it does after a while, as nobody asks for results */
	const tellAgent = () => {
		if (current.current) send({ ...current.current, op: "stop", since: MAX_PINGS }).catch(() => {})
		current.current = null
	}
	// leaving the page stops it
	useEffect(
		() => () => {
			session.current++
			tellAgent()
		},
		[]
	)

	function stop() {
		session.current++
		tellAgent()
		setAway(false)
		setStarting(false)
		setRun((r) => r && { ...r, running: false, paused: false })
	}

	/** the agent stops, and what is here stays to go on with */
	function pause() {
		const me = ++session.current
		const at = current.current
		current.current = null
		setAway(false)
		setRun((r) => r && { ...r, running: false, paused: true })
		if (!at) return
		send({ ...at, op: "stop", since: have.current })
			// what came in since the last look
			.then((r) => session.current === me && r.results?.length && setRun((x) => x?.paused ? { ...x, results: x.results.concat(r.results) } : x))
			.catch(() => {})
	}

	async function start(on?: Run) {
		const target = on ? on.ip || on.target : text.trim()
		const from = on?.system ?? system
		if (!target) return setProblem(t`Type an address or a host name.`)
		if (/[\s,;]/.test(target)) return setProblem(t`One target at a time.`)
		if (!from) return setProblem(t`There is no agent to ping from.`)
		if (on) session.current++
		else stop()
		const me = session.current
		setProblem("")
		if (!on) setRun(null)
		setStarting(true)
		const failed = (e: unknown) => {
			const x = e as { status?: number; response?: { message?: string }; message?: string }
			// no answer at all, or a proxy's
			if (!x.status || (x.status >= 502 && x.status <= 504)) return ""
			return x.response?.message || x.message || String(e)
		}
		let r: PingResponse
		try {
			r = await send({ system: from, op: "start", target })
		} catch (e) {
			if (session.current !== me) return
			setStarting(false)
			return setProblem(failed(e) || t`The hub can't be reached`)
		}
		const at = { system: from, id: r.id }
		if (session.current !== me) {
			// stopped in the meantime
			send({ ...at, op: "stop", since: MAX_PINGS }).catch(() => {})
			return
		}
		current.current = at
		setStarting(false)
		have.current = 0
		const before = on?.results.length ?? 0
		let failures = 0
		setRun(on ? { ...on, running: true, paused: false } : { target, system: from, agent: systems[from]?.name ?? "", ip: r.ip, results: [], running: true })
		while (session.current === me) {
			await sleep(1000)
			if (session.current !== me) return
			try {
				r = await send({ ...at, op: "state", since: have.current })
				if (session.current !== me) return
				failures = 0
				setAway(false)
				if (r.gone) {
					current.current = null
					setProblem(t`The agent has restarted, which ended the ping.`)
					setRun((x) => x && { ...x, running: false })
					return
				}
				have.current += r.results.length
				const { results, running } = r
				setRun((x) => x && { ...x, results: x.results.concat(results).slice(0, MAX_PINGS), running })
				// those before a pause count too
				if (running && before + have.current >= MAX_PINGS) return stop()
				if (!running) {
					current.current = null
					return
				}
			} catch (e) {
				if (session.current !== me) return
				// the agent goes on: what it found meanwhile comes when it can be reached again
				const why = failed(e)
				setAway(true)
				if (why && ++failures > 60) {
					stop()
					return setProblem(why)
				}
				await sleep(1000)
			}
		}
	}

	const live = starting || !!run?.running || !!run?.paused
	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-4">
				<CardTitle className="mb-1 flex items-center gap-2">
					<ActivityIcon className="size-5 text-muted-foreground" />
					<Trans>Ping</Trans>
				</CardTitle>
				<CardDescription>
					<Trans>
						A ping every second from an agent, until you stop it or {MAX_PINGS} have been sent. The first {LEARN} set the average that the
						others are compared with.
					</Trans>
					{canEdit && (
						<>
							{" "}
							<Link href={getPagePath($router, "settings", { name: "network-tools" })} className="underline underline-offset-2">
								<Trans>Colour settings</Trans>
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
					placeholder="8.8.8.8"
					aria-label={t`Ping target`}
					value={text}
					onChange={(e) => setText(e.target.value)}
					spellCheck={false}
					autoCapitalize="none"
				/>
				<AgentSelect agents={agents} system={system} setChosen={setChosen} />
				<Button type="submit" className="h-9" disabled={isReadOnlyUser()}>
					<PlayIcon className="size-4 me-1.5" />
					<Trans>Ping</Trans>
				</Button>
				{run?.running && (
					<Button type="button" variant="outline" className="h-9 min-w-24" onClick={pause}>
						<PauseIcon className="size-4 me-1.5" />
						<Trans>Pause</Trans>
					</Button>
				)}
				{run?.paused && (
					<Button type="button" variant="outline" className="h-9 min-w-24" onClick={() => start(run)} disabled={starting}>
						<PlayIcon className="size-4 me-1.5" />
						<Trans>Resume</Trans>
					</Button>
				)}
				{live && (
					<Button type="button" variant="outline" className="h-9" onClick={stop}>
						<SquareIcon className="size-3.5 me-1.5" />
						<Trans>Stop</Trans>
					</Button>
				)}
			</form>
			{problem && <p className="text-sm text-red-600 dark:text-red-400 mb-3">{problem}</p>}
			{starting && !run && <LoaderCircleIcon className="size-5 animate-spin opacity-60" />}
			{run && <PingView run={run} away={away} levels={levels} />}
		</Card>
	)
}

function PingView({ run, away, levels: set }: { run: Run; away: boolean; levels: PingLevels }) {
	const { t } = useLingui()
	const s = useMemo(() => pingStats(run.results), [run.results])
	const base = useMemo(() => baseline(run.results), [run.results])
	const levels = useMemo(() => levelsFor(base.avg, set), [base.avg, set])
	const time = (v?: number) => (v === undefined ? (s.sent ? t`Unknown` : "") : `${ms(v)} ms`)
	return (
		<div className="grid gap-4">
			<div className="flex flex-wrap items-end gap-x-8 gap-y-3">
				<div className="min-w-0">
					<div className="font-medium truncate">
						{run.target}
						{run.ip !== run.target && <span className="font-normal text-muted-foreground"> · {run.ip}</span>}
					</div>
					<div className="text-xs text-muted-foreground">
						{run.running ? (
							away ? (
								<span className="text-amber-600 dark:text-amber-400 flex items-center gap-1">
									<TriangleAlertIcon className="size-3.5" />
									<Trans>No connection to the agent, trying again...</Trans>
								</span>
							) : (
								<Trans>Pinging from {run.agent}</Trans>
							)
						) : run.paused ? (
							<Trans>Paused</Trans>
						) : run.results.length >= MAX_PINGS ? (
							<Trans>Finished after {MAX_PINGS} pings</Trans>
						) : (
							<Trans>Stopped</Trans>
						)}
					</div>
				</div>
				<Figure label={<Trans>Pings</Trans>}>{s.sent}</Figure>
				<Figure
					label={<Trans>Lost</Trans>}
					className={s.sent > s.answered ? "text-red-600 dark:text-red-400" : "text-green-600 dark:text-green-500"}
				>
					{s.sent - s.answered} <span className="text-xs font-normal">({s.loss.toFixed(s.loss > 0 && s.loss < 10 ? 1 : 0)}%)</span>
				</Figure>
				<Figure label={<Trans>Last</Trans>}>{time(s.last)}</Figure>
				<Figure label={<Trans>Min</Trans>}>{time(s.min)}</Figure>
				<Figure label={<Trans>Average</Trans>}>{time(s.avg)}</Figure>
				<Figure label={<Trans>Max (95th percentile)</Trans>} title={t`95 of 100 answers were this fast or faster`}>
					{time(s.p95)}
				</Figure>
				<Figure label={<Trans>Slowest</Trans>}>{time(s.max)}</Figure>
				{((run.running && !away) || run.paused) && <Songololo asleep={run.paused} />}
			</div>

			<div className="border rounded-md p-3 min-h-24">
				<Dots results={run.results} running={run.running} levels={levels} />
			</div>
			<Legend avg={base.avg} levels={levels} />
		</div>
	)
}

function Figure({ label, title, className, children }: { label: ReactNode; title?: string; className?: string; children: ReactNode }) {
	return (
		<div title={title}>
			<div className="text-xs text-muted-foreground">{label}</div>
			<div className={cn("text-lg font-semibold tabular-nums leading-tight min-h-6", className)}>{children}</div>
		</div>
	)
}

const Dots = memo(function Dots({ results, running, levels }: { results: number[]; running: boolean; levels: PingLevels }) {
	const { t } = useLingui()
	const base = baseline(results)
	const words = { learn: t`sets the average`, good: "", near: "", amber: "", red: "", lost: "" }
	return (
		<div className="flex flex-wrap gap-1">
			{results.map((v, i) => {
				const band = bandOf(v, i, base, levels)
				if (band === "lost") {
					return (
						<span key={i} title={`#${i + 1} · ${t`lost`}`}>
							<BombIcon className="size-3.5 fill-red-500/70 text-red-600 dark:text-red-400 trace-new" />
						</span>
					)
				}
				const over = base.avg ? (v / base.avg - 1) * 100 : 0
				const compared = band === "learn" ? words.learn : `${over > 0 ? "+" : ""}${over.toFixed(1)}%`
				return (
					<span
						key={i}
						className="size-3.5 rounded-full trace-new"
						style={{ background: colorOf(v, i, base, levels) }}
						title={`#${i + 1} · ${ms(v)} ms · ${compared}`}
					/>
				)
			})}
			{running && <span className="size-3.5 rounded-full border border-muted-foreground/50 animate-pulse" />}
		</div>
	)
})

/** what the colours mean, in ms once the average is known */
function Legend({ avg, levels: { amber, red, drop } }: { avg?: number; levels: PingLevels }) {
	const { t } = useLingui()
	const known = { count: 0, avg: 1000 }
	const upTo = (share: number) => (avg ? t`up to ${ms(avg * (1 + share / 100))} ms` : "")
	const at = (share: number) => 1000 * (1 + share / 100)
	const color = (v: number) => (v ? colorOf(v, 9, known, { amber, red, drop }) : colorOf(1, 0, { count: 9 }, { amber, red, drop }))
	const item = (key: string, dots: number[], text: ReactNode) => (
		<span key={key} className="inline-flex items-center gap-1.5">
			<span className="inline-flex gap-0.5">
				{dots.map((v) => (
					<span key={v} className="size-2.5 rounded-full" style={{ background: color(v) }} />
				))}
			</span>
			{text}
		</span>
	)
	return (
		<div className="flex flex-wrap gap-x-5 gap-y-1.5 text-xs text-muted-foreground tabular-nums">
			{item("learn", [0], avg ? <Trans>First {LEARN}: {ms(avg)} ms on average</Trans> : <Trans>First {LEARN}: finding the average</Trans>)}
			{item("good", [1000], <Trans>at or below the average</Trans>)}
			{item("near", [at(amber * 0.25), at(amber * 0.6), at(amber)], <>+{amber}% {upTo(amber)}</>)}
			{red > amber && item("amber", [at(amber + (red - amber) * 0.1), at((amber + red) / 2), at(red)], <>+{red}% {upTo(red)}</>)}
			{item("red", [at(red + 5), at(red + 25), at(red + 45)], <Trans>slower</Trans>)}
			<span className="inline-flex items-center gap-1.5">
				<BombIcon className="size-3.5 fill-red-500/70 text-red-600 dark:text-red-400" />
				<Trans>lost: no answer in 2 seconds</Trans>
			</span>
		</div>
	)
}
