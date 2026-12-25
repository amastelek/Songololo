import { t } from "@lingui/core/macro"
import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { ArrowDownIcon, ArrowUpIcon, GaugeIcon, LoaderCircleIcon } from "lucide-react"
import { memo, useCallback, useEffect, useMemo, useState } from "react"
import { Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts"
import { FeatureGate, FeatureSwitch } from "@/components/feature-switch"
import { FooterRepoLink } from "@/components/footer-repo-link"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { toast } from "@/components/ui/use-toast"
import { isReadOnlyUser, pb } from "@/lib/api"
import { $allSystemsById } from "@/lib/stores"
import { cn } from "@/lib/utils"
import type { SpeedtestRecord, SystemRecord } from "@/types"

const DAYS = 30
/** results shown above the graph, newest first */
const SHOWN = 3

function mbps(v: number) {
	return v >= 100 ? v.toFixed(0) : v.toFixed(1)
}

function Stat({ icon, label, value, unit }: { icon: React.ReactNode; label: React.ReactNode; value: string; unit: string }) {
	return (
		<div className="flex flex-col gap-0.5">
			<span className="text-xs text-muted-foreground flex items-center gap-1">
				{icon}
				{label}
			</span>
			<span className="text-xl font-semibold tabular-nums">
				{value}
				<span className="text-sm font-normal text-muted-foreground ms-1">{unit}</span>
			</span>
		</div>
	)
}

/** one test result: when, the readings, and the server it ran against */
function Result({ r, latest }: { r: SpeedtestRecord; latest: boolean }) {
	return (
		<div className={cn("rounded-lg border p-4 min-w-0", latest ? "bg-muted/40" : "opacity-85")}>
			<div className="flex items-center justify-between gap-2 mb-3 text-xs text-muted-foreground">
				<span className="tabular-nums">
					{r.number ? `#${r.number} · ` : ""}
					{new Date(r.timestamp).toLocaleString()}
				</span>
				{latest && (
					<span className="font-medium text-foreground">
						<Trans>Latest</Trans>
					</span>
				)}
			</div>
			{r.error ? (
				<p className="text-sm text-red-500 break-words">{r.error}</p>
			) : (
				<>
					<div className="flex flex-wrap justify-between gap-x-4 gap-y-3">
						<Stat icon={<ArrowDownIcon className="size-3" />} label={<Trans>Download</Trans>} value={mbps(r.download)} unit="Mbps" />
						<Stat icon={<ArrowUpIcon className="size-3" />} label={<Trans>Upload</Trans>} value={mbps(r.upload)} unit="Mbps" />
						<Stat icon={<GaugeIcon className="size-3" />} label={<Trans>Ping</Trans>} value={r.ping.toFixed(1)} unit="ms" />
						<Stat icon={null} label={<Trans>Jitter</Trans>} value={r.jitter.toFixed(1)} unit="ms" />
					</div>
					<p className="text-xs text-muted-foreground mt-3 truncate" title={[r.server, r.isp].filter(Boolean).join(" · ")}>
						{r.result_url && (
							<>
								<a href={r.result_url} target="_blank" rel="noreferrer" className="underline">
									<Trans>result</Trans>
								</a>
								{" · "}
							</>
						)}
						{[r.server, r.isp].filter(Boolean).join(" · ")}
					</p>
				</>
			)}
		</div>
	)
}

function SystemSpeedtests({ system, rows, readOnly }: { system: SystemRecord; rows: SpeedtestRecord[]; readOnly: boolean }) {
	const [running, setRunning] = useState(false)
	const [startedAt, setStartedAt] = useState(0)
	const latest = rows[0]

	// stop the "Testing…" spinner as soon as a result from this run lands (via realtime),
	// instead of waiting out the fallback timeout — covers both success and error rows
	useEffect(() => {
		if (running && latest && latest.timestamp >= startedAt - 2000) {
			setRunning(false)
		}
	}, [running, latest, startedAt])
	const chartData = useMemo(
		() =>
			[...rows]
				.reverse()
				.filter((r) => !r.error)
				.map((r) => ({ t: r.timestamp, download: r.download, upload: r.upload, ping: r.ping })),
		[rows]
	)

	const run = async () => {
		setStartedAt(Date.now())
		setRunning(true)
		try {
			await pb.send("/api/beszel/speedtest/run", { method: "POST", body: { system: system.id } })
			toast({ title: t`Speed test started`, description: t`It takes about a minute; the result will appear here.` })
			// fallback: clear the spinner if no result row arrives (e.g. agent offline); the
			// effect above clears it as soon as the result lands
			setTimeout(() => setRunning(false), 120_000)
		} catch (e) {
			setRunning(false)
			toast({ title: t`Error`, description: (e as Error).message, variant: "destructive" })
		}
	}

	return (
		<Card className="w-full px-3 py-5 sm:px-6">
			<div className="flex flex-wrap items-start justify-between gap-3 mb-4">
				<h3 className="font-semibold text-lg">{system.name}</h3>
				{!readOnly && (
					<Button variant="outline" size="sm" onClick={run} disabled={running}>
						{running ? <LoaderCircleIcon className="size-4 me-1.5 animate-spin" /> : <GaugeIcon className="size-4 me-1.5" />}
						{running ? <Trans>Testing…</Trans> : <Trans>Test now</Trans>}
					</Button>
				)}
			</div>

			{latest ? (
				<div className="grid gap-3 md:grid-cols-3 mb-5">
					{rows.slice(0, SHOWN).map((r, i) => (
						<Result key={r.id} r={r} latest={i === 0} />
					))}
				</div>
			) : (
				<p className="text-sm text-muted-foreground mb-4">
					<Trans>No results yet.</Trans>
				</p>
			)}

			{chartData.length > 1 && (
				<ResponsiveContainer width="100%" height={200}>
					<AreaChart data={chartData} margin={{ top: 5, right: 5, bottom: 0, left: -10 }}>
						<defs>
							<linearGradient id={`dl-${system.id}`} x1="0" y1="0" x2="0" y2="1">
								<stop offset="5%" stopColor="var(--chart-2)" stopOpacity={0.5} />
								<stop offset="95%" stopColor="var(--chart-2)" stopOpacity={0.05} />
							</linearGradient>
							<linearGradient id={`ul-${system.id}`} x1="0" y1="0" x2="0" y2="1">
								<stop offset="5%" stopColor="var(--chart-1)" stopOpacity={0.4} />
								<stop offset="95%" stopColor="var(--chart-1)" stopOpacity={0.05} />
							</linearGradient>
						</defs>
						<CartesianGrid strokeDasharray="3 3" opacity={0.15} />
						<XAxis
							dataKey="t"
							type="number"
							domain={["dataMin", "dataMax"]}
							scale="time"
							tickFormatter={(v) => new Date(v).toLocaleDateString(undefined, { month: "short", day: "numeric" })}
							tick={{ fontSize: 11 }}
							minTickGap={40}
						/>
						<YAxis tick={{ fontSize: 11 }} width={40} />
						<Tooltip
							labelFormatter={(v) => new Date(v).toLocaleString()}
							formatter={(v: number, n: string) => [`${mbps(v)} Mbps`, n === "download" ? t`Download` : t`Upload`]}
							contentStyle={{ fontSize: 12, borderRadius: 8, background: "var(--background)", border: "1px solid var(--border)" }}
						/>
						<Area type="monotone" dataKey="download" stroke="var(--chart-2)" fill={`url(#dl-${system.id})`} strokeWidth={1.5} />
						<Area type="monotone" dataKey="upload" stroke="var(--chart-1)" fill={`url(#ul-${system.id})`} strokeWidth={1.5} />
					</AreaChart>
				</ResponsiveContainer>
			)}
		</Card>
	)
}

function SpeedtestList() {
	const systems = useStore($allSystemsById)
	const [rows, setRows] = useState<SpeedtestRecord[] | null>(null)
	const readOnly = isReadOnlyUser()

	const load = useCallback(async () => {
		const since = Date.now() - DAYS * 86400_000
		try {
			const list = await pb.collection<SpeedtestRecord>("speedtest_results").getFullList({
				filter: pb.filter("timestamp > {:s}", { s: since }),
				sort: "-timestamp",
				requestKey: "speedtests",
			})
			setRows(list)
		} catch (e) {
			if (!(e as { isAbort?: boolean })?.isAbort) setRows([])
		}
	}, [])

	useEffect(() => {
		load()
		let unsub: (() => void) | undefined
		pb.collection("speedtest_results")
			.subscribe("*", () => load())
			.then((u) => {
				unsub = u
			})
		return () => unsub?.()
	}, [load])

	const bySystem = useMemo(() => {
		const m = new Map<string, SpeedtestRecord[]>()
		for (const r of rows ?? []) {
			const a = m.get(r.system) ?? []
			a.push(r)
			m.set(r.system, a)
		}
		return m
	}, [rows])

	if (rows === null) {
		return <LoaderCircleIcon className="animate-spin size-10 opacity-60 mx-auto my-16" />
	}

	// show a card per system that has results, plus any connected system with none yet
	const ids = new Set<string>(bySystem.keys())
	for (const id of Object.keys(systems)) ids.add(id)
	const list = [...ids].map((id) => systems[id]).filter(Boolean) as SystemRecord[]
	list.sort((a, b) => a.name.localeCompare(b.name))

	return (
		<div className="flex flex-col gap-4">
			<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="p-0">
					<CardTitle className="mb-2 flex items-center gap-3">
						<Trans>Speed test</Trans>
						<FeatureSwitch name="speedtest" />
					</CardTitle>
					<CardDescription>
						<Trans>
							Each agent runs an Ookla speed test once a day at a random time between midnight and 8am, kept for 30 days.
							Turn it off with the slider, or run one now with Test now.
						</Trans>
					</CardDescription>
				</CardHeader>
			</Card>
			{list.map((system) => (
				<SystemSpeedtests key={system.id} system={system} rows={bySystem.get(system.id) ?? []} readOnly={readOnly} />
			))}
		</div>
	)
}

export default memo(() => {
	const { t } = useLingui()
	useEffect(() => {
		document.title = `${t`Speed test`} / Songololo`
	}, [t])
	return (
		<>
			<FeatureGate name="speedtest" title={<Trans>Speed test</Trans>}>
				<SpeedtestList />
			</FeatureGate>
			<FooterRepoLink />
		</>
	)
})
