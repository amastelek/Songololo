import { Trans } from "@lingui/react/macro"
import { DropletIcon, LoaderCircleIcon, ThermometerIcon } from "lucide-react"
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react"
import { DeviceWebLink } from "@/components/device-web-link"
import { Badge } from "@/components/ui/badge"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { pb } from "@/lib/api"
import { isSensorAlert, sensorStatusClass } from "@/lib/snmp"
import { cn } from "@/lib/utils"
import type { SnmpMetric, SnmpNodeRecord } from "@/types"

const SnmpNodeSheet = lazy(() => import("@/components/snmp-table/node-sheet").then((m) => ({ default: m.SnmpNodeSheet })))

const coolingMetrics = (n: SnmpNodeRecord) => (n.metrics ?? []).filter((m) => m.c === "cooling")
const hasCooling = (n: SnmpNodeRecord) => coolingMetrics(n).some((m) => m.u === "C" || m.u === "F" || m.u === "%")

function range(ms: SnmpMetric[]) {
	if (ms.length === 0) return null
	let lo = Infinity
	let hi = -Infinity
	for (const m of ms) {
		if (m.v === undefined || m.v === null) continue
		if (m.v < lo) lo = m.v
		if (m.v > hi) hi = m.v
	}
	return lo === Infinity ? null : { lo, hi }
}

function Reading({ m }: { m: SnmpMetric }) {
	const alert = isSensorAlert(m.s)
	const value =
		m.v !== undefined && m.v !== null ? `${m.v}${m.u === "%" ? " %" : m.u ? ` °${m.u}` : ""}` : m.t || "—"
	return (
		<div className={cn("rounded-md border px-2.5 py-1.5 min-w-0", alert ? "border-red-500/40" : "border-border/60")}>
			<div className="text-[0.7rem] text-muted-foreground truncate" title={m.l}>
				{m.l}
			</div>
			<div className="flex items-baseline justify-between gap-1">
				<span className="text-sm font-medium tabular-nums truncate">{value}</span>
				{m.s && m.s !== "Normal" && <span className={cn("text-[0.65rem] truncate", sensorStatusClass(m.s))}>{m.s}</span>}
			</div>
		</div>
	)
}

function SensorCard({ node, onOpen }: { node: SnmpNodeRecord; onOpen: (n: SnmpNodeRecord) => void }) {
	const metrics = useMemo(() => coolingMetrics(node), [node])
	const temps = metrics.filter((m) => m.u === "C" || m.u === "F")
	const hums = metrics.filter((m) => m.u === "%" && /humidity|rh\b/i.test(m.l))
	// a CRAC reports a system status; prefer it, else the number of sensors in alert
	const sysStatus = metrics.find((m) => /system status|operating state/i.test(m.l) && m.t)
	const alerts = useMemo(() => metrics.filter((m) => isSensorAlert(m.s)).length, [metrics])

	const tr = range(temps.filter((m) => /return air|^temperature|air temp/i.test(m.l))) ?? range(temps)
	const hr = range(hums.filter((m) => /return/i.test(m.l))) ?? range(hums)
	const fmt = (r: { lo: number; hi: number } | null, suffix: string) =>
		r ? (r.lo === r.hi ? `${r.lo}${suffix}` : `${r.lo}–${r.hi}${suffix}`) : null

	return (
		<Card className="w-full px-3 py-4 sm:px-5">
			<button type="button" className="w-full text-start" onClick={() => onOpen(node)}>
				<div className="flex flex-wrap items-center gap-x-3 gap-y-1 mb-3">
					<span className="font-medium hover:underline">{node.name}</span>
					<DeviceWebLink host={node.host} className="font-mono text-xs text-muted-foreground" />
					{tr && (
						<Badge variant="outline" className="gap-1">
							<ThermometerIcon className="size-3" />
							{fmt(tr, ` °${temps[0]?.u ?? "C"}`)}
						</Badge>
					)}
					{hr && (
						<Badge variant="outline" className="gap-1">
							<DropletIcon className="size-3" />
							{fmt(hr, " %")}
						</Badge>
					)}
					{sysStatus && (
						<Badge variant="outline" className={cn(sensorStatusClass(sysStatus.t))}>
							{sysStatus.t}
						</Badge>
					)}
					{alerts > 0 && (
						<Badge variant="outline" className="gap-1 border-red-500/40 text-red-600 dark:text-red-400">
							<Trans>{alerts} in alert</Trans>
						</Badge>
					)}
					<span className="text-xs text-muted-foreground ms-auto">
						<Trans>{metrics.length} readings · click for all</Trans>
					</span>
				</div>
			</button>
			<div className="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-4 gap-2 max-h-72 overflow-y-auto">
				{metrics.map((m) => (
					<Reading key={m.k} m={m} />
				))}
			</div>
		</Card>
	)
}

/** Cooling units and environment monitors read over SNMP (Liebert/Vertiv, AKCP, ...), shown on the Cooling page. */
export function EnvironmentSensors() {
	const [nodes, setNodes] = useState<SnmpNodeRecord[] | null>(null)
	const [sheetOpen, setSheetOpen] = useState(false)
	const active = useRef<SnmpNodeRecord | null>(null)

	const load = useCallback(async () => {
		try {
			const list = await pb.collection<SnmpNodeRecord>("snmp_nodes").getFullList({
				sort: "name",
				requestKey: "env-sensors",
			})
			setNodes(list.filter(hasCooling))
		} catch (e) {
			if (!(e as { isAbort?: boolean })?.isAbort) setNodes([])
		}
	}, [])

	useEffect(() => {
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [load])

	const open = (n: SnmpNodeRecord) => {
		active.current = n
		setSheetOpen(true)
	}

	if (nodes === null) {
		return <LoaderCircleIcon className="animate-spin size-8 opacity-60 mx-auto my-10" />
	}
	if (nodes.length === 0) return null

	return (
		<div className="flex flex-col gap-4">
			<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="p-0">
					<CardTitle className="mb-2">
						<Trans>Cooling &amp; environment (SNMP)</Trans>
					</CardTitle>
					<CardDescription>
						<Trans>
							Cooling units and environment monitors read over SNMP — Liebert/Vertiv CRAC units (main cooling metrics
							only) and AKCP sensors. Click a device for all of its readings.
						</Trans>
					</CardDescription>
				</CardHeader>
			</Card>
			{nodes.map((n) => (
				<SensorCard key={n.id} node={n} onOpen={open} />
			))}
			<Suspense fallback={null}>
				<SnmpNodeSheet sheetOpen={sheetOpen} setSheetOpen={setSheetOpen} activeNode={active} onChanged={load} />
			</Suspense>
		</div>
	)
}
