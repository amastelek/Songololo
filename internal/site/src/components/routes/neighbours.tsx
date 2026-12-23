import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { memo, useEffect, useMemo, useState } from "react"
import { FeatureGate, FeatureSwitch } from "@/components/feature-switch"
import { DeviceWebLink } from "@/components/device-web-link"
import { FooterRepoLink } from "@/components/footer-repo-link"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { pb } from "@/lib/api"
import { $allSystemsById } from "@/lib/stores"

/** Every LLDP/CDP neighbour: from polled SNMP devices, and agent hosts via lldpd (fork addition) */

interface NeighbourRow {
	system: string
	device: string
	name: string
	host?: string
	agentHost?: boolean
	at: number
	port: string
	proto: string
	neighbour: string
	mac?: string
	remPort?: string
	addr?: string
	desc?: string
	polledId?: string
}

const Page = memo(() => {
	const { t } = useLingui()
	const systems = useStore($allSystemsById)
	const [rows, setRows] = useState<NeighbourRow[] | null>(null)
	const [filter, setFilter] = useState("")

	useEffect(() => {
		document.title = `${t`Neighbours`} / Songololo`
	}, [t])

	useEffect(() => {
		const load = () =>
			pb
				.send<NeighbourRow[]>("/api/beszel/neighbours", { requestKey: "neighbours" })
				.then(setRows)
				.catch(() => setRows((r) => r ?? []))
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [])

	const shown = useMemo(() => {
		const f = filter.trim().toLowerCase()
		if (!f) return rows ?? []
		return (rows ?? []).filter((r) =>
			[r.name, r.port, r.neighbour, r.remPort, r.addr, r.desc, r.mac, r.proto, systems[r.system]?.name]
				.filter(Boolean)
				.some((v) => String(v).toLowerCase().includes(f))
		)
	}, [rows, filter, systems])

	const devices = useMemo(() => new Set((rows ?? []).map((r) => r.system + r.name)).size, [rows])

	return (
		<>
			<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
				<CardHeader className="p-0 mb-4 flex flex-row flex-wrap items-start justify-between gap-3">
					<div>
						<CardTitle className="mb-2 flex items-center gap-3">
							<Trans>Neighbours (LLDP / CDP)</Trans>
							<FeatureSwitch name="lldp" />
						</CardTitle>
						<CardDescription>
							<Trans>
								What every polled device and agent host sees on its ports over LLDP and CDP. Agent hosts report theirs
								through lldpd, which the agent installer sets up. Refreshed every 10 minutes.
							</Trans>
						</CardDescription>
						{rows && rows.length > 0 && (
							<p className="text-xs text-muted-foreground mt-2">
								<Trans>
									{rows.length} neighbours on {devices} devices
								</Trans>
							</p>
						)}
					</div>
					<Input
						className="w-full sm:w-64"
						placeholder={t`Filter...`}
						value={filter}
						onChange={(e) => setFilter(e.target.value)}
					/>
				</CardHeader>
				{rows === null ? (
					<p className="text-sm text-muted-foreground">
						<Trans>Loading...</Trans>
					</p>
				) : shown.length === 0 ? (
					<p className="text-sm text-muted-foreground">
						{rows.length ? (
							<Trans>No neighbours match the filter.</Trans>
						) : (
							<Trans>
								No neighbours yet. SNMP devices report them with their MAC tables (every 10 minutes); agent hosts
								need lldpd and "Agent host neighbours" on in Settings, Nodes.
							</Trans>
						)}
					</p>
				) : (
					<div className="overflow-x-auto border rounded-md">
						<table className="w-full text-sm">
							<thead>
								<tr className="border-b text-left [&>th]:px-3 [&>th]:py-2 [&>th]:font-medium [&>th]:text-muted-foreground [&>th]:whitespace-nowrap">
									<th>
										<Trans>Device</Trans>
									</th>
									<th>
										<Trans>Local port</Trans>
									</th>
									<th>
										<Trans>Neighbour</Trans>
									</th>
									<th>
										<Trans>Its port</Trans>
									</th>
									<th>
										<Trans>Address</Trans>
									</th>
									<th>
										<Trans>Platform</Trans>
									</th>
									<th>
										<Trans>Protocol</Trans>
									</th>
									<th>
										<Trans>Agent</Trans>
									</th>
								</tr>
							</thead>
							<tbody>
								{shown.map((r, i) => (
									<tr key={i} className="border-b last:border-0 align-top [&>td]:px-3 [&>td]:py-2">
										<td className="whitespace-nowrap">
											<div className="font-medium">{r.name}</div>
											{r.host && (
												<div className="text-xs text-muted-foreground font-mono">
													<DeviceWebLink host={r.host} />
												</div>
											)}
										</td>
										<td className="font-mono text-xs whitespace-nowrap">{r.port}</td>
										<td>
											<div className="flex items-center gap-2 whitespace-nowrap">
												<span className="font-medium">{r.neighbour || r.mac || "—"}</span>
												{r.polledId && (
													<span className="rounded bg-muted px-1.5 py-0.5 text-[0.7rem] text-muted-foreground">
														<Trans>polled</Trans>
													</span>
												)}
											</div>
											{r.neighbour && r.mac && <div className="font-mono text-xs text-muted-foreground">{r.mac}</div>}
										</td>
										<td className="whitespace-nowrap">{r.remPort}</td>
										<td className="font-mono text-xs whitespace-nowrap">
											{r.addr ? <DeviceWebLink host={r.addr} /> : null}
										</td>
										<td className="text-muted-foreground max-w-80">
											<div className="line-clamp-2" title={r.desc}>
												{r.desc}
											</div>
										</td>
										<td className="text-xs uppercase text-muted-foreground">{r.proto}</td>
										<td className="text-muted-foreground whitespace-nowrap">{systems[r.system]?.name ?? ""}</td>
									</tr>
								))}
							</tbody>
						</table>
					</div>
				)}
			</Card>
			<FooterRepoLink />
		</>
	)
})

export default memo(() => (
	<FeatureGate name="lldp" title={<Trans>Neighbours (LLDP / CDP)</Trans>}>
		<Page />
	</FeatureGate>
))
