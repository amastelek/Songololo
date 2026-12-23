import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { ChevronLeftIcon, ChevronRightIcon, DownloadIcon, LoaderCircleIcon } from "lucide-react"
import { Fragment, memo, useEffect, useMemo, useState } from "react"
import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts"
import { FeatureGate, FeatureSwitch } from "@/components/feature-switch"
import { FieldDevices } from "@/components/field/field-devices"
import { FooterRepoLink } from "@/components/footer-repo-link"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { pb } from "@/lib/api"
import { formatKwh, formatWatts, nextYmonth, prevYmonth, projectKwh, ymonth, ymonthLabel } from "@/lib/snmp"
import { $allSystemsById } from "@/lib/stores"
import type { SnmpEnergyRecord } from "@/types"

interface DeviceRow {
	device: string
	name: string
	system: string
	/** kWh per ymonth: the Total meter when present, otherwise the sum of meters */
	months: Map<number, number>
	meters: Map<string, Map<number, SnmpEnergyRecord>>
	/** record set used for the device total in the selected month (for projection/peak) */
	cur?: { kwh: number; peak: number; avg?: number; proj: number | null }
}

/** Monthly kWh from all power meters polled over SNMP / Modbus */
const Page = memo(() => {
	const { t } = useLingui()
	const systems = useStore($allSystemsById)
	const [ym, setYm] = useState(ymonth())
	const [records, setRecords] = useState<SnmpEnergyRecord[] | undefined>()
	const [filter, setFilter] = useState("")
	const [expanded, setExpanded] = useState<Set<string>>(new Set())

	useEffect(() => {
		document.title = `${t`Energy`} / Songololo`
	}, [t])

	// the selected month and the 11 before it
	const months = useMemo(() => {
		const list = [ym]
		for (let i = 0; i < 11; i++) list.unshift(prevYmonth(list[0]))
		return list
	}, [ym])

	useEffect(() => {
		setRecords(undefined)
		pb.collection<SnmpEnergyRecord>("snmp_energy")
			.getFullList({
				filter: pb.filter("ymonth>={:from} && ymonth<={:to}", { from: months[0], to: ym }),
				sort: "name,meter",
				requestKey: "snmp-energy",
			})
			.then(setRecords)
			.catch((e) => {
				if (!e?.isAbort) console.error(e)
			})
	}, [ym])

	const rows = useMemo(() => {
		const byDevice = new Map<string, DeviceRow>()
		for (const r of records ?? []) {
			let row = byDevice.get(r.device)
			if (!row) {
				row = { device: r.device, name: r.name, system: r.system, months: new Map(), meters: new Map() }
				byDevice.set(r.device, row)
			}
			const m = row.meters.get(r.meter) ?? new Map()
			m.set(r.ymonth, r)
			row.meters.set(r.meter, m)
		}
		for (const row of byDevice.values()) {
			const total = row.meters.get("Total")
			const parts = total ? [total] : [...row.meters.values()]
			for (const month of months) {
				let kwh = 0
				let any = false
				for (const p of parts) {
					const rec = p.get(month)
					if (rec) {
						kwh += rec.kwh
						any = true
					}
				}
				if (any) row.months.set(month, kwh)
			}
			// selected month details
			let kwh = 0
			let peak = 0
			let avgW = 0
			let proj: number | null = 0
			let found = false
			for (const p of parts) {
				const rec = p.get(ym)
				if (!rec) continue
				found = true
				kwh += rec.kwh
				peak += rec.peakw || 0
				if (rec.samples) avgW += rec.wsum / rec.samples
				const pr = ym === ymonth() ? projectKwh(rec.kwh, rec.ymonth, rec.firstts, rec.lastts) : rec.kwh
				proj = pr === null || proj === null ? null : proj + pr
			}
			if (found) row.cur = { kwh, peak, avg: avgW || undefined, proj }
		}
		const f = filter.toLowerCase()
		return [...byDevice.values()]
			.filter((r) => !f || r.name.toLowerCase().includes(f) || (systems[r.system]?.name ?? "").toLowerCase().includes(f))
			.sort((a, b) => (b.cur?.kwh ?? 0) - (a.cur?.kwh ?? 0) || a.name.localeCompare(b.name))
	}, [records, months, ym, filter, systems])

	const totals = useMemo(() => {
		const per = months.map((m) => rows.reduce((sum, r) => sum + (r.months.get(m) ?? 0), 0))
		const cur = rows.reduce((s, r) => s + (r.cur?.kwh ?? 0), 0)
		const proj = rows.reduce<number | null>((s, r) => (s === null || r.cur?.proj === null ? null : s + (r.cur?.proj ?? 0)), 0)
		const power = rows.reduce((s, r) => s + (r.cur?.avg ?? 0), 0)
		return { per, cur, proj, power }
	}, [rows, months])

	const isCurrent = ym === ymonth()
	const chartData = months.map((m, i) => ({ month: ymonthLabel(m), kwh: Math.round(totals.per[i] * 10) / 10 }))

	function exportCsv() {
		const head = ["Agent", "Device", "Meter", ...months.map(ymonthLabel)]
		const lines = [head.join(",")]
		for (const r of rows) {
			const agent = systems[r.system]?.name ?? r.system
			lines.push([agent, r.name, "(device total)", ...months.map((m) => r.months.get(m)?.toFixed(3) ?? "")].map(csv).join(","))
			for (const [meter, recs] of r.meters) {
				lines.push([agent, r.name, meter, ...months.map((m) => recs.get(m)?.kwh.toFixed(3) ?? "")].map(csv).join(","))
			}
		}
		const blob = new Blob([lines.join("\n")], { type: "text/csv" })
		const a = document.createElement("a")
		a.href = URL.createObjectURL(blob)
		a.download = `energy-${ymonthLabel(months[0])}-to-${ymonthLabel(ym)}.csv`
		a.click()
		URL.revokeObjectURL(a.href)
	}

	return (
		<>
			<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="p-0 mb-4">
					<div className="grid md:flex gap-x-5 gap-y-3 w-full items-end">
						<div className="px-2 sm:px-1">
							<CardTitle className="mb-2 flex items-center gap-3">
								<Trans>Energy</Trans>
								<FeatureSwitch name="energy" />
							</CardTitle>
							<CardDescription>
								<Trans>
									kWh per month from PDUs, panels, meters and other devices with power readings. A device's total uses its
									Total meter when it has one, so sub-meters aren't counted twice.
								</Trans>
							</CardDescription>
						</div>
						<div className="flex gap-2 ms-auto items-center">
							<Button variant="outline" size="icon" aria-label={t`Previous month`} onClick={() => setYm(prevYmonth(ym))}>
								<ChevronLeftIcon className="size-4" />
							</Button>
							<span className="font-medium tabular-nums w-20 text-center">{ymonthLabel(ym)}</span>
							<Button
								variant="outline"
								size="icon"
								aria-label={t`Next month`}
								disabled={isCurrent}
								onClick={() => setYm(nextYmonth(ym))}
							>
								<ChevronRightIcon className="size-4" />
							</Button>
							<Input className="h-9 w-44" placeholder={t`Filter...`} value={filter} onChange={(e) => setFilter(e.target.value)} />
							<Button variant="outline" size="icon" aria-label="CSV" onClick={exportCsv} disabled={!rows.length}>
								<DownloadIcon className="size-4" />
							</Button>
						</div>
					</div>
				</CardHeader>

				<div className="grid grid-cols-2 md:grid-cols-4 gap-3 mb-5">
					<Stat label={isCurrent ? t`This month so far` : t`Month total`} value={formatKwh(totals.cur)} />
					<Stat label={t`Projected for month`} value={isCurrent ? (totals.proj !== null ? formatKwh(totals.proj) : "-") : formatKwh(totals.cur)} />
					<Stat label={t`Previous month`} value={formatKwh(totals.per[10])} />
					<Stat label={t`Average load`} value={totals.power ? formatWatts(totals.power) : "-"} />
				</div>

				{totals.per.some((v) => v > 0) && (
					<div className="h-48 mb-5">
						<ResponsiveContainer width="100%" height="100%">
							<BarChart data={chartData} margin={{ top: 4, right: 8, left: 0, bottom: 0 }}>
								<CartesianGrid vertical={false} strokeOpacity={0.3} />
								<XAxis dataKey="month" fontSize={11} />
								<YAxis width={56} fontSize={11} />
								<Tooltip formatter={(v) => [formatKwh(v as number), "kWh"]} contentStyle={{ fontSize: 12 }} />
								<Bar dataKey="kwh" fill="var(--chart-1)" radius={[3, 3, 0, 0]} isAnimationActive={false} />
							</BarChart>
						</ResponsiveContainer>
					</div>
				)}

				<div className="overflow-x-auto border rounded-md">
					<table className="w-full text-sm text-nowrap">
						<thead>
							<tr className="border-b-2 text-left text-muted-foreground">
								<th className="px-3 py-2 font-medium">
									<Trans>Device</Trans>
								</th>
								<th className="px-3 py-2 font-medium">
									<Trans>Agent</Trans>
								</th>
								<th className="px-3 py-2 font-medium text-end">{ymonthLabel(ym)}</th>
								{isCurrent && (
									<th className="px-3 py-2 font-medium text-end">
										<Trans>Projected</Trans>
									</th>
								)}
								<th className="px-3 py-2 font-medium text-end">
									<Trans>Peak</Trans>
								</th>
								<th className="px-3 py-2 font-medium text-end">
									<Trans>Average</Trans>
								</th>
								{months.slice(0, 11).reverse().map((m) => (
									<th key={m} className="px-3 py-2 font-medium text-end">
										{ymonthLabel(m)}
									</th>
								))}
							</tr>
						</thead>
						<tbody>
							{!records && (
								<tr>
									<td colSpan={17} className="h-24 text-center">
										<LoaderCircleIcon className="animate-spin size-8 opacity-60 mx-auto" />
									</td>
								</tr>
							)}
							{records && !rows.length && (
								<tr>
									<td colSpan={17} className="h-24 text-center text-muted-foreground">
										<Trans>No energy readings for these months yet.</Trans>
									</td>
								</tr>
							)}
							{rows.map((r) => {
								const open = expanded.has(r.device)
								const multi = r.meters.size > 1
								return (
									<Fragment key={r.device}>
										<tr
											className={`border-b ${multi ? "cursor-pointer hover:bg-muted/40" : ""}`}
											onClick={() =>
												multi &&
												setExpanded((cur) => {
													const next = new Set(cur)
													open ? next.delete(r.device) : next.add(r.device)
													return next
												})
											}
										>
											<td className="px-3 py-2 font-medium">
												{multi && <span className="text-muted-foreground me-1">{open ? "▾" : "▸"}</span>}
												{r.name}
											</td>
											<td className="px-3 py-2">{systems[r.system]?.name ?? ""}</td>
											<td className="px-3 py-2 text-end tabular-nums">{r.cur ? formatKwh(r.cur.kwh) : "-"}</td>
											{isCurrent && (
												<td className="px-3 py-2 text-end tabular-nums text-muted-foreground">
													{r.cur?.proj ? formatKwh(r.cur.proj) : "-"}
												</td>
											)}
											<td className="px-3 py-2 text-end tabular-nums">{r.cur?.peak ? formatWatts(r.cur.peak) : "-"}</td>
											<td className="px-3 py-2 text-end tabular-nums">{r.cur?.avg ? formatWatts(r.cur.avg) : "-"}</td>
											{months.slice(0, 11).reverse().map((m) => (
												<td key={m} className="px-3 py-2 text-end tabular-nums text-muted-foreground">
													{r.months.has(m) ? formatKwh(r.months.get(m), 0) : ""}
												</td>
											))}
										</tr>
										{open &&
											[...r.meters.entries()].map(([meter, recs]) => {
												const c = recs.get(ym)
												return (
													<tr key={`${r.device}-${meter}`} className="border-b bg-muted/20 text-xs">
														<td className="ps-8 pe-3 py-1.5">{meter}</td>
														<td />
														<td className="px-3 py-1.5 text-end tabular-nums">{c ? formatKwh(c.kwh, 2) : "-"}</td>
														{isCurrent && (
															<td className="px-3 py-1.5 text-end tabular-nums text-muted-foreground">
																{c ? formatKwh(projectKwh(c.kwh, c.ymonth, c.firstts, c.lastts)) : "-"}
															</td>
														)}
														<td className="px-3 py-1.5 text-end tabular-nums">{c?.peakw ? formatWatts(c.peakw) : "-"}</td>
														<td className="px-3 py-1.5 text-end tabular-nums">
															{c?.samples ? formatWatts(c.wsum / c.samples) : "-"}
														</td>
														{months.slice(0, 11).reverse().map((m) => (
															<td key={m} className="px-3 py-1.5 text-end tabular-nums text-muted-foreground">
																{recs.has(m) ? formatKwh(recs.get(m)?.kwh, 0) : ""}
															</td>
														))}
													</tr>
												)
											})}
									</Fragment>
								)
							})}
							{rows.length > 0 && (
								<tr className="border-t-2 font-medium">
									<td className="px-3 py-2">
										<Trans>Total</Trans>
									</td>
									<td />
									<td className="px-3 py-2 text-end tabular-nums">{formatKwh(totals.cur)}</td>
									{isCurrent && (
										<td className="px-3 py-2 text-end tabular-nums">{totals.proj !== null ? formatKwh(totals.proj) : "-"}</td>
									)}
									<td />
									<td className="px-3 py-2 text-end tabular-nums">{totals.power ? formatWatts(totals.power) : "-"}</td>
									{totals.per.slice(0, 11).reverse().map((v, i) => (
										<td key={i} className="px-3 py-2 text-end tabular-nums">
											{v ? formatKwh(v, 0) : ""}
										</td>
									))}
								</tr>
							)}
						</tbody>
					</table>
				</div>
				{isCurrent && (
					<p className="text-xs text-muted-foreground mt-3">
						<Trans>
							Projection scales what was measured so far to the whole month. Months follow the hub's local time.
						</Trans>
					</p>
				)}
			</Card>
			<div className="mt-4">
				<FieldDevices protocol="modbus" />
			</div>
			<FooterRepoLink />
		</>
	)
})

function Stat({ label, value }: { label: string; value: string }) {
	return (
		<div className="rounded-md border p-3">
			<div className="text-xs text-muted-foreground">{label}</div>
			<div className="text-xl font-semibold tabular-nums">{value}</div>
		</div>
	)
}

function csv(v: string) {
	return /[",\n]/.test(v) ? `"${v.replaceAll('"', '""')}"` : v
}

export default memo(() => (
	<FeatureGate name="energy" title={<Trans>Energy</Trans>}>
		<Page />
	</FeatureGate>
))
