import { Trans, useLingui } from "@lingui/react/macro"
import { ChevronLeftIcon, ChevronRightIcon, PauseIcon, PlayIcon, RefreshCwIcon, RotateCcwIcon, TriangleAlertIcon, WaypointsIcon } from "lucide-react"
import { type PointerEvent as ReactPointerEvent, useCallback, useEffect, useMemo, useRef, useState } from "react"
import { AgentSelect, useAgent } from "@/components/tools/agent-select"
import { BgpGraph, EXCHANGE_COLORS, type Player, REST, TRANSIT_COLORS } from "@/components/tools/bgp-graph"
import { Songololo } from "@/components/tools/songololo"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { isReadOnlyUser, pb } from "@/lib/api"
import { BINS, type Change, combine, histogram, isExchange, type Peer, type PeerGroup, peerGroups, type PlayData, Replay, shortName, withExchanges } from "@/lib/bgp"
import { cn } from "@/lib/utils"

/** BGP info (fork addition): who announces an agent's public address, and a replay of its past day (internal/hub/bgp.go). */

interface Address {
	ip: string
	/** agent; speedtest: of an earlier speed test; host: the address the hub connects to */
	from: string
	at: number
	prefix: string
	asns: number[] | null
	holder?: string
	rpki?: string
	prefixes?: string[]
	/** those with the address in them, the narrowest first */
	covering?: string[]
	peers?: Peer[]
}

/** the routes to the address itself: all the prefixes it is in, put together */
const ALL = "all"

const SPEEDS = [0.25, 0.5, 1, 2, 5]
const message = (e: unknown) => {
	const x = e as { response?: { message?: string }; message?: string }
	return x.response?.message || x.message || ""
}
const clock = (at: number) => new Date(at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" })
const day = (at: number) => new Date(at).toLocaleDateString([], { weekday: "short", day: "numeric", month: "short" })

const ripe = (what: string | number) => `https://stat.ripe.net/resource/${encodeURIComponent(what)}`

export function BgpTool() {
	const { t } = useLingui()
	const { agents, system, setChosen } = useAgent()
	const [info, setInfo] = useState<Address[]>()
	const [which, setWhich] = useState(0)
	const [prefix, setPrefix] = useState("")
	const [play, setPlay] = useState<{ prefix: string; data: PlayData }>()
	const [problem, setProblem] = useState("")
	const [again, setAgain] = useState(0)
	const readOnly = isReadOnlyUser()

	// biome-ignore lint/correctness/useExhaustiveDependencies: again asks for it once more
	useEffect(() => {
		if (!system || readOnly) return
		let left = false
		setInfo(undefined)
		setPlay(undefined)
		setPrefix("")
		setProblem("")
		setWhich(0)
		pb.send<Address[]>("/api/beszel/tools/bgp", { query: { system }, requestKey: null })
			.then((list) => {
				if (left) return
				setInfo(list)
				const first = Math.max(0, list.findIndex((a) => a.asns?.length))
				setWhich(first)
				setPrefix(list[first]?.asns?.length ? ALL : "")
			})
			.catch((e) => !left && setProblem(message(e) || t`The hub can't be reached.`))
		return () => {
			left = true
		}
	}, [system, again, readOnly])

	const address = info?.[which]
	const covering = address?.covering ?? []
	const wanted = !address || !prefix ? "" : prefix === ALL ? (covering.length ? covering : [address.prefix]).join(" ") : prefix
	const groups = useMemo(() => peerGroups(address?.peers ?? []), [address])

	// biome-ignore lint/correctness/useExhaustiveDependencies: again asks for it once more
	useEffect(() => {
		if (!wanted) return
		let left = false
		setProblem("")
		setPlay(undefined)
		Promise.all(wanted.split(" ").map((prefix) => pb.send<PlayData>("/api/beszel/tools/bgp/play", { query: { prefix }, requestKey: null })))
			.then((plays) => !left && setPlay({ prefix: wanted, data: combine(plays) }))
			.catch((e) => !left && setProblem(message(e) || t`The hub can't be reached.`))
		return () => {
			left = true
		}
	}, [wanted, again])

	const asn = address?.asns?.[0]
	const choices = useMemo(() => [...new Set([address?.prefix ?? "", ...(address?.prefixes ?? [])])].filter(Boolean).slice(0, 500), [address])
	const loading = !problem && !readOnly && system && (!info || (wanted && play?.prefix !== wanted))
	const rpki: Record<string, [string, string]> = {
		valid: [t`valid`, "text-green-600 dark:text-green-500"],
		invalid_asn: [t`invalid: another AS may announce it`, "text-red-600 dark:text-red-500"],
		invalid_length: [t`invalid: longer than allowed`, "text-red-600 dark:text-red-500"],
		unknown: [t`not signed`, "text-amber-600 dark:text-amber-400"],
	}

	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-4">
				<CardTitle className="mb-1 flex items-center gap-2">
					<WaypointsIcon className="size-5 text-muted-foreground" />
					<Trans>BGP info</Trans>
				</CardTitle>
				<CardDescription>
					<Trans>
						Who announces the public address of an agent, and how the internet's routes to it changed in the past day, as seen by the route collectors of{" "}
						<a href="https://ris.ripe.net" target="_blank" rel="noopener noreferrer" className="underline underline-offset-2">
							RIPE
						</a>
						.
					</Trans>
				</CardDescription>
			</CardHeader>

			<div className="flex flex-wrap items-center gap-2">
				<AgentSelect agents={agents} system={system} setChosen={setChosen} />
				{info && info.length > 1 && (
					<div className="flex rounded-md border p-0.5">
						{info.map((a, i) => (
							<button
								key={a.ip}
								type="button"
								disabled={!a.asns?.length}
								onClick={() => {
									setWhich(i)
									setPrefix(ALL)
								}}
								className={cn("cursor-pointer rounded px-2.5 py-1 text-sm disabled:opacity-40", i === which ? "bg-accent font-medium" : "text-muted-foreground")}
							>
								{a.ip.includes(":") ? "IPv6" : "IPv4"}
							</button>
						))}
					</div>
				)}
				{prefix && (
					<Select value={prefix} onValueChange={setPrefix}>
						<SelectTrigger className="h-9 w-fit min-w-44 tabular-nums" aria-label={t`Prefix`}>
							<SelectValue />
						</SelectTrigger>
						<SelectContent className="max-h-80">
							<SelectItem value={ALL} className="tabular-nums">
								<Trans>Routes to {address?.ip}</Trans>
							</SelectItem>
							{choices.map((p) => (
								<SelectItem key={p} value={p} className="tabular-nums">
									<Trans>Only {p}</Trans>
								</SelectItem>
							))}
						</SelectContent>
					</Select>
				)}
				{!readOnly && (
					<Button variant="ghost" size="icon" className="size-9" onClick={() => setAgain((n) => n + 1)} title={t`Look again`} aria-label={t`Look again`}>
						<RefreshCwIcon className="size-4" />
					</Button>
				)}
				{loading && (
					<>
						<span className="text-sm text-muted-foreground">{info ? <Trans>Getting the past day from RIPE…</Trans> : <Trans>Looking up the agent's public address…</Trans>}</span>
						<Songololo />
					</>
				)}
			</div>
			{readOnly && (
				<p className="mt-3 text-sm text-muted-foreground">
					<Trans>Read-only users can't run network tools.</Trans>
				</p>
			)}
			{problem && (
				<p className="mt-3 flex items-start gap-2 text-sm text-amber-600 dark:text-amber-400">
					<TriangleAlertIcon className="size-4 mt-0.5 shrink-0" />
					{problem}
				</p>
			)}

			{address && (
				<div className="mt-4 flex flex-wrap gap-x-8 gap-y-3">
					<Fact label={t`Public address`} note={address.from === "speedtest" ? t`from the speed test of ${new Date(address.at).toLocaleString()}` : address.from === "host" ? t`the address the hub uses` : undefined}>
						{address.ip}
					</Fact>
					{asn ? (
						<>
							<Fact label={t`Announced by`} note={address.asns && address.asns.length > 1 ? t`and by ${address.asns.slice(1).map((n) => `AS${n}`).join(", ")}` : undefined}>
								<a href={ripe(`AS${asn}`)} target="_blank" rel="noopener noreferrer" className="underline-offset-2 hover:underline">
									AS{asn}
								</a>{" "}
								<span className="font-normal">{shortName(address.holder)}</span>
							</Fact>
							<Fact label={covering.length > 1 ? t`In the prefixes` : t`Prefix`}>
								{(covering.length ? covering : [address.prefix]).map((p, i) => (
									<span key={p}>
										{i > 0 && ", "}
										<a href={ripe(p)} target="_blank" rel="noopener noreferrer" className="underline-offset-2 hover:underline">
											{p}
										</a>
									</span>
								))}
							</Fact>
							<Fact label={t`RPKI`} className={rpki[address.rpki ?? ""]?.[1]}>
								{rpki[address.rpki ?? ""]?.[0] ?? address.rpki ?? t`Unknown`}
							</Fact>
							{!!address.prefixes?.length && <Fact label={t`Prefixes of this AS`}>{address.prefixes.length}</Fact>}
						</>
					) : (
						<Fact label={t`Announced by`}>
							<Trans>Nobody, as far as RIPE can see</Trans>
						</Fact>
					)}
				</div>
			)}
			{play && play.prefix === wanted && <Playback key={`${play.prefix} ${play.data.end}`} data={play.data} groups={groups} peers={address?.peers ?? []} />}
		</Card>
	)
}

function Fact({ label, note, className, children }: { label: string; note?: string; className?: string; children: React.ReactNode }) {
	return (
		<div>
			<div className="text-xs text-muted-foreground">{label}</div>
			<div className={cn("font-semibold tabular-nums", className)}>{children}</div>
			{note && <div className="text-xs text-muted-foreground">{note}</div>}
		</div>
	)
}

interface Row extends PeerGroup {
	list: number[]
	color?: string
}

function Playback({ data: plain, groups, peers }: { data: PlayData; groups: PeerGroup[]; peers: Peer[] }) {
	const { t } = useLingui()
	const data = useMemo(() => withExchanges(plain, groups), [plain, groups])
	const replay = useMemo(() => new Replay(data), [data])
	const bins = useMemo(() => histogram(replay), [replay])
	const { rows, colors, main } = useMemo(() => {
		const ups = replay.allUpstreams()
		const colors = new Map<number, string>()
		const main = new Set<number>()
		const rows: Row[] = groups.map((g) => ({ ...g, list: ups.filter((n) => g.asns.has(n)) }))
		const rest = ups.filter((n) => !groups.some((g) => g.asns.has(n)))
		const other = rows.find((g) => g.kind === "other")
		if (other) other.list.push(...rest)
		else if (rest.length) rows.push({ kind: "other", name: "", asns: new Set(rest), list: rest })
		let exchanges = 0
		for (const row of rows) {
			if (row.kind === "exchange") {
				// the peers at an exchange have its color
				row.color = EXCHANGE_COLORS[exchanges++] ?? REST
				colors.set(-exchanges, row.color)
				main.add(-exchanges)
				for (const n of row.list) colors.set(n, row.color)
			} else {
				const palette = row.kind === "transit" ? TRANSIT_COLORS : groups.length ? [] : [...TRANSIT_COLORS, ...EXCHANGE_COLORS]
				row.list.slice(0, palette.length).forEach((n, i) => {
					colors.set(n, palette[i])
					main.add(n)
				})
			}
		}
		return { rows: rows.filter((r) => r.list.length || r.kind === "transit"), colors, main }
	}, [replay, groups])
	const met = useMemo(() => new Map(peers.map((p) => [p.asn, p.exchanges])), [peers])
	const [all, setAll] = useState(false)
	const player = useRef<Player>({ playing: true, speed: 1 })
	const [speed, setSpeed] = useState(1)
	const [lit, setLit] = useState<number>()
	const [over, setOver] = useState<number>()
	const [, tick] = useState(0)
	const cursor = useRef<HTMLDivElement>(null)
	const track = useRef<HTMLDivElement>(null)
	const span = Math.max(1, data.end - data.start)
	const shown = useRef("")

	const onTime = useCallback(() => {
		const key = `${Math.floor(replay.now / 1000)} ${replay.next} ${player.current.playing}`
		if (key !== shown.current) tick((n) => n + 1)
		shown.current = key
	}, [replay])
	const onFrame = useCallback(() => {
		if (cursor.current) cursor.current.style.left = `${((replay.now - data.start) / span) * 100}%`
	}, [replay, data.start, span])

	const jump = (at: number) => {
		replay.seek(at)
		onTime()
	}
	const toPointer = (e: ReactPointerEvent) => {
		const box = track.current?.getBoundingClientRect()
		if (box) jump(data.start + ((e.clientX - box.left) / box.width) * span)
	}
	const step = (by: 1 | -1) => {
		player.current.playing = false
		// next is the first one that hasn't happened; those of the same moment go together
		const at = by > 0 ? replay.changes[replay.next]?.at : replay.changes[replay.next - 1]?.at
		jump(at === undefined ? (by > 0 ? data.end : data.start) : by > 0 ? at : at - 1)
	}
	const toggle = () => {
		if (!player.current.playing && replay.now >= data.end) replay.seek(data.start)
		player.current.playing = !player.current.playing
		onTime()
	}

	if (!data.sources.length) {
		return (
			<p className="mt-5 text-sm text-muted-foreground">
				<Trans>RIPE's route collectors have no routes to {data.prefix} from the past day.</Trans>
			</p>
		)
	}
	const { playing } = player.current
	const ended = replay.now >= data.end
	const most = Math.max(1, ...bins.map((b) => b.moved + b.gone))
	const now = new Map(replay.upstreams().map((u) => [u.asn, u.count]))
	const named = (asn: number) => (isExchange(asn) ? replay.name(asn) : `AS${asn}${replay.name(asn) ? ` ${replay.name(asn)}` : ""}`)
	const share = (n: number) => {
		const part = (n / Math.max(1, replay.reached)) * 100
		return part > 0 && part < 1 ? "<1%" : `${Math.round(part)}%`
	}
	const kinds = { transit: t`Transit (IPT)`, exchange: t`Peering at`, other: groups.length ? t`Other neighbours` : t`Comes in through` }
	const FEW = 10
	const recent = replay.changes.slice(Math.max(0, replay.next - 6), replay.next).reverse()
	const total = replay.current.length
	const withdrawn = replay.changes.filter((c) => c.to < 0).length

	const about = () => {
		if (over === undefined) return null
		const node = replay.nodes.get(over)
		const own = data.sources.findIndex((s, i) => s.asn === over && replay.current[i] >= 0)
		return (
			<>
				<span className="font-medium text-foreground">{named(over)}</span>
				{over === replay.origin ? null : node?.count ? (
					<>
						{" · "}
						<Trans>
							{node.count} of {replay.reached} routes go through it
						</Trans>
					</>
				) : (
					<>
						{" · "}
						<Trans>not on any route at this moment</Trans>
					</>
				)}
				{!!met.get(over)?.length && (
					<>
						{" · "}
						<Trans>meets {named(replay.origin)} at {met.get(over)?.join(", ")}</Trans>
					</>
				)}
				{own >= 0 && over !== replay.origin && <> · {data.paths[replay.current[own]].map((n) => replay.label(n)).join(" → ")}</>}
			</>
		)
	}

	return (
		<div className="mt-5">
			<div className="grid gap-1.5">
				{rows.map((row) => {
					const list = all ? row.list : row.list.slice(0, FEW)
					const sum = row.list.reduce((n, asn) => n + (now.get(asn) ?? 0), 0)
					return (
						<div key={`${row.kind} ${row.name}`} className="flex flex-wrap items-center gap-1.5">
							<span className="me-1 inline-flex min-w-44 items-center gap-1.5 text-sm">
								{row.kind === "exchange" && <span className="size-2.5 rounded-xs" style={{ background: row.color }} />}
								<span>
									<span className="text-muted-foreground">{kinds[row.kind]}</span> {row.name && <span className="font-medium">{row.name}</span>}
								</span>
								<span className="text-muted-foreground tabular-nums">{share(sum)}</span>
							</span>
							{!row.list.length && (
								<span className="text-sm text-muted-foreground">
									<Trans>none: only peers hear this prefix</Trans>
								</span>
							)}
							{list.map((asn) => (
								<button
									key={asn}
									type="button"
									onMouseEnter={() => setLit(asn)}
									onMouseLeave={() => setLit(undefined)}
									onFocus={() => setLit(asn)}
									onBlur={() => setLit(undefined)}
									className={cn("inline-flex items-center gap-1.5 rounded border px-2 py-0.5 text-sm tabular-nums hover:bg-accent", !now.get(asn) && "opacity-50")}
									title={[`AS${asn} ${data.names[asn] ?? ""}`, ...(met.get(asn) ?? [])].join("\n")}
								>
									{row.kind !== "exchange" && <span className="size-2.5 rounded-full" style={{ background: colors.get(asn) ?? REST }} />}
									{replay.name(asn).slice(0, 28) || `AS${asn}`}
									{row.list.length > 1 && <span className="text-muted-foreground">{row.kind === "exchange" ? (now.get(asn) ?? 0) : share(now.get(asn) ?? 0)}</span>}
								</button>
							))}
							{row.list.length > FEW && (
								<button type="button" className="cursor-pointer px-1 text-sm text-muted-foreground underline-offset-2 hover:underline" onClick={() => setAll(!all)}>
									{all ? <Trans>fewer</Trans> : <Trans>{row.list.length - FEW} more</Trans>}
								</button>
							)}
						</div>
					)
				})}
			</div>
			<div className="mt-2 min-h-5 text-sm text-muted-foreground tabular-nums">
				{about() ?? (
					<Trans>
						{replay.reached} of {total} routers that report to RIPE have a route. Hover over a network for its name.
					</Trans>
				)}
			</div>

			<BgpGraph replay={replay} player={player} colors={colors} main={main} lit={lit} onHover={setOver} onTime={onTime} onFrame={onFrame} />

			<div className="mt-2 flex flex-wrap items-center gap-2">
				<Button size="icon" className="size-10" onClick={toggle} title={playing ? t`Pause` : ended ? t`Play again` : t`Play`} aria-label={playing ? t`Pause` : ended ? t`Play again` : t`Play`}>
					{playing ? <PauseIcon className="size-4" /> : ended ? <RotateCcwIcon className="size-4" /> : <PlayIcon className="size-4" />}
				</Button>
				<Button variant="outline" size="icon" className="size-9" disabled={!replay.next} onClick={() => step(-1)} title={t`The change before`} aria-label={t`The change before`}>
					<ChevronLeftIcon className="size-4" />
				</Button>
				<Button
					variant="outline"
					size="icon"
					className="size-9"
					disabled={replay.next >= replay.changes.length}
					onClick={() => step(1)}
					title={t`The next change`}
					aria-label={t`The next change`}
				>
					<ChevronRightIcon className="size-4" />
				</Button>
				<Select
					value={String(speed)}
					onValueChange={(v) => {
						setSpeed(Number(v))
						player.current.speed = Number(v)
					}}
				>
					<SelectTrigger className="h-9 w-20" aria-label={t`Speed`}>
						<SelectValue />
					</SelectTrigger>
					<SelectContent>
						{SPEEDS.map((s) => (
							<SelectItem key={s} value={String(s)}>
								{s}×
							</SelectItem>
						))}
					</SelectContent>
				</Select>
				<div className="ms-1 tabular-nums">
					<span className="text-xl font-bold">{clock(replay.now)}</span> <span className="text-sm text-muted-foreground">{day(replay.now)}</span>
				</div>
				<div className="ms-auto text-sm text-muted-foreground tabular-nums">
					{replay.changes.length ? (
						<Trans>
							{replay.next} of {replay.changes.length} changes, {withdrawn} of them withdrawals
						</Trans>
					) : (
						<Trans>No route changed in the past day</Trans>
					)}
				</div>
			</div>

			<div
				ref={track}
				className="relative mt-2 h-14 cursor-pointer touch-none overflow-hidden rounded-md border bg-muted/30"
				role="slider"
				tabIndex={0}
				aria-label={t`Time`}
				aria-valuemin={data.start}
				aria-valuemax={data.end}
				aria-valuenow={Math.round(replay.now)}
				aria-valuetext={`${day(replay.now)} ${clock(replay.now)}`}
				onPointerDown={(e) => {
					e.currentTarget.setPointerCapture(e.pointerId)
					toPointer(e)
				}}
				onPointerMove={(e) => e.buttons && toPointer(e)}
				onKeyDown={(e) => {
					if (e.key === "ArrowLeft") step(-1)
					else if (e.key === "ArrowRight") step(1)
					else if (e.key === " ") toggle()
					else return
					e.preventDefault()
				}}
			>
				<Bars bins={bins} most={most} start={data.start} span={span} />
				<div ref={cursor} className="pointer-events-none absolute inset-y-0 w-0.5 -translate-x-1/2 bg-foreground">
					<div className="absolute -top-0.5 left-1/2 size-2.5 -translate-x-1/2 rotate-45 bg-foreground" />
				</div>
			</div>
			<div className="mt-1 flex justify-between text-xs text-muted-foreground tabular-nums">
				<span>
					{day(data.start)} {clock(data.start).slice(0, 5)}
				</span>
				<span className="inline-flex items-center gap-4">
					<span className="inline-flex items-center gap-1.5">
						<span className="size-2.5 rounded-sm bg-green-500" />
						<Trans>another route</Trans>
					</span>
					<span className="inline-flex items-center gap-1.5">
						<span className="size-2.5 rounded-sm bg-red-500" />
						<Trans>withdrawn</Trans>
					</span>
				</span>
				<span>
					{day(data.end)} {clock(data.end).slice(0, 5)}
				</span>
			</div>

			{replay.changes.length > 0 && (
				<div className="mt-4 min-h-36 text-sm">
					{recent.map((c, i) => (
						<ChangeLine key={replay.next - i} change={c} replay={replay} named={named} />
					))}
					{!recent.length && (
						<p className="text-muted-foreground">
							<Trans>Nothing has changed up to this moment.</Trans>
						</p>
					)}
				</div>
			)}
			<p className="mt-2 text-xs text-muted-foreground">
				{replay.same > 0 && <Trans>{replay.same} more updates left the route as it was. </Trans>}
				{data.cut && <Trans>There were too many changes to show the whole day. </Trans>}
				<Trans>
					Data from{" "}
					<a href={ripe(data.prefix.split(", ")[0])} target="_blank" rel="noopener noreferrer" className="underline underline-offset-2">
						RIPEstat
					</a>{" "}
					of the RIPE NCC, after its BGPlay. Who meets at which exchange is from{" "}
					<a href={`https://www.peeringdb.com/asn/${replay.origin}`} target="_blank" rel="noopener noreferrer" className="underline underline-offset-2">
						PeeringDB
					</a>
					.
				</Trans>
			</p>
		</div>
	)
}

function Bars({ bins, most, start, span }: { bins: { moved: number; gone: number }[]; most: number; start: number; span: number }) {
	const { t } = useLingui()
	return useMemo(
		() => (
			<svg viewBox={`0 0 ${BINS} 100`} preserveAspectRatio="none" className="absolute inset-0 size-full" aria-hidden>
				{bins.map((b, i) => {
					if (!b.moved && !b.gone) return null
					// by the root, so that a few changes show beside a storm
					const high = 8 + 84 * Math.sqrt((b.moved + b.gone) / most)
					const red = (high * b.gone) / (b.moved + b.gone)
					const at = new Date(start + (i / BINS) * span).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
					return (
						<g key={i}>
							<title>{t`${at}: ${b.moved} other routes, ${b.gone} withdrawn`}</title>
							<rect x={i + 0.12} width={0.76} y={100 - high} height={high - red} className="fill-green-500" />
							<rect x={i + 0.12} width={0.76} y={100 - red} height={red} className="fill-red-500" />
						</g>
					)
				})}
			</svg>
		),
		[bins, most, start, span, t]
	)
}

function ChangeLine({ change, replay, named }: { change: Change; replay: Replay; named: (asn: number) => string }) {
	const source = replay.data.sources[change.source]
	const path = (p: number) => replay.data.paths[p].slice(1).map((n) => replay.label(n)).join(" → ") + (replay.data.prefixes ? ` (${replay.data.prefixes[p]})` : "")
	const up = [change.from, change.to].map((p) => replay.upstreamOf(p))
	return (
		<div className="flex gap-3 truncate py-0.5 tabular-nums">
			<span className="text-muted-foreground">{clock(change.at)}</span>
			<span className={cn("mt-1.5 size-2 shrink-0 rounded-full", change.to < 0 ? "bg-red-500" : "bg-green-500")} />
			<span className="truncate" title={change.to < 0 ? undefined : replay.data.paths[change.to].map(named).join(" → ")}>
				<span className="font-medium">{named(source.asn)}</span>{" "}
				<span className="text-muted-foreground">
					{change.to < 0 ? (
						<Trans>lost its route</Trans>
					) : change.from < 0 ? (
						<Trans>has a route: {path(change.to)}</Trans>
					) : up[0] !== up[1] && up[1] !== undefined ? (
						<Trans>
							now comes in through {named(up[1])}: {path(change.to)}
						</Trans>
					) : (
						<Trans>now goes by {path(change.to)}</Trans>
					)}
				</span>
			</span>
		</div>
	)
}
