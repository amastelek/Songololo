import { Trans, useLingui } from "@lingui/react/macro"
import { ActivityIcon, BombIcon, LoaderCircleIcon, PlayIcon, SquareIcon, TriangleAlertIcon } from "lucide-react"
import { memo, type ReactNode, useEffect, useMemo, useRef, useState } from "react"
import { AgentSelect, useAgent } from "@/components/tools/agent-select"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { isReadOnlyUser, pb } from "@/lib/api"
import { formatMs } from "@/lib/nettrace"
import { AMBER, bandOf, baseline, colorOf, GREEN, LEARN, MAX_PINGS, pingStats } from "@/lib/ping"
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
	agent: string
	ip: string
	results: number[]
	running: boolean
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
	const session = useRef(0)
	const current = useRef<{ system: string; id: string } | null>(null)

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
		setRun((r) => r && { ...r, running: false })
	}

	async function start() {
		const target = text.trim()
		if (!target) return setProblem(t`Type an address or a host name.`)
		if (/[\s,;]/.test(target)) return setProblem(t`One target at a time.`)
		if (!system) return setProblem(t`There is no agent to ping from.`)
		stop()
		const me = session.current
		setProblem("")
		setRun(null)
		setStarting(true)
		const failed = (e: unknown) => {
			const x = e as { status?: number; response?: { message?: string }; message?: string }
			// no answer at all, or a proxy's
			if (!x.status || (x.status >= 502 && x.status <= 504)) return ""
			return x.response?.message || x.message || String(e)
		}
		let r: PingResponse
		try {
			r = await send({ system, op: "start", target })
		} catch (e) {
			if (session.current !== me) return
			setStarting(false)
			return setProblem(failed(e) || t`The hub can't be reached`)
		}
		const at = { system, id: r.id }
		if (session.current !== me) {
			// stopped in the meantime
			send({ ...at, op: "stop", since: MAX_PINGS }).catch(() => {})
			return
		}
		current.current = at
		setStarting(false)
		let have = 0
		let failures = 0
		setRun({ target, agent: systems[system]?.name ?? "", ip: r.ip, results: [], running: true })
		while (session.current === me) {
			await sleep(1000)
			if (session.current !== me) return
			try {
				r = await send({ ...at, op: "state", since: have })
				if (session.current !== me) return
				failures = 0
				setAway(false)
				if (r.gone) {
					current.current = null
					setProblem(t`The agent has restarted, which ended the ping.`)
					setRun((x) => x && { ...x, running: false })
					return
				}
				have += r.results.length
				const { results, running } = r
				setRun((x) => x && { ...x, results: x.results.concat(results), running })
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

	const live = starting || !!run?.running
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
				{live && (
					<Button type="button" variant="outline" className="h-9" onClick={stop}>
						<SquareIcon className="size-3.5 me-1.5" />
						<Trans>Stop</Trans>
					</Button>
				)}
			</form>
			{problem && <p className="text-sm text-red-600 dark:text-red-400 mb-3">{problem}</p>}
			{starting && <LoaderCircleIcon className="size-5 animate-spin opacity-60" />}
			{run && <PingView run={run} away={away} />}
		</Card>
	)
}

function PingView({ run, away }: { run: Run; away: boolean }) {
	const { t } = useLingui()
	const s = useMemo(() => pingStats(run.results), [run.results])
	const base = useMemo(() => baseline(run.results), [run.results])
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
			</div>

			<div className="border rounded-md p-3 min-h-24">
				<Dots results={run.results} running={run.running} />
			</div>
			<Legend avg={base.avg} />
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

const Dots = memo(function Dots({ results, running }: { results: number[]; running: boolean }) {
	const { t } = useLingui()
	const base = baseline(results)
	const words = { learn: t`sets the average`, good: "", near: "", amber: "", red: "", lost: "" }
	return (
		<div className="flex flex-wrap gap-1">
			{results.map((v, i) => {
				const band = bandOf(v, i, base)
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
						style={{ background: colorOf(v, i, base) }}
						title={`#${i + 1} · ${ms(v)} ms · ${compared}`}
					/>
				)
			})}
			{running && <span className="size-3.5 rounded-full border border-muted-foreground/50 animate-pulse" />}
		</div>
	)
})

/** what the colours mean, in ms once the average is known */
function Legend({ avg }: { avg?: number }) {
	const { t } = useLingui()
	const known = { count: 0, avg: 1000 }
	const upTo = (share: number) => (avg ? t`up to ${ms(avg * (1 + share))} ms` : "")
	const item = (key: string, dots: number[], text: ReactNode) => (
		<span key={key} className="inline-flex items-center gap-1.5">
			<span className="inline-flex gap-0.5">
				{dots.map((v) => (
					<span key={v} className="size-2.5 rounded-full" style={{ background: v ? colorOf(v, 9, known) : colorOf(1, 0, { count: 9 }) }} />
				))}
			</span>
			{text}
		</span>
	)
	return (
		<div className="flex flex-wrap gap-x-5 gap-y-1.5 text-xs text-muted-foreground tabular-nums">
			{item("learn", [0], avg ? <Trans>First {LEARN}: {ms(avg)} ms on average</Trans> : <Trans>First {LEARN}: finding the average</Trans>)}
			{item("good", [1000], <Trans>at or below the average</Trans>)}
			{item("near", [1005, 1012, 1020], <>+{GREEN * 100}% {upTo(GREEN)}</>)}
			{item("amber", [1025, 1037, 1050], <>+{AMBER * 100}% {upTo(AMBER)}</>)}
			{item("red", [1100, 1300, 1500], <Trans>slower</Trans>)}
			<span className="inline-flex items-center gap-1.5">
				<BombIcon className="size-3.5 fill-red-500/70 text-red-600 dark:text-red-400" />
				<Trans>lost: no answer in 2 seconds</Trans>
			</span>
		</div>
	)
}
