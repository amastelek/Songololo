import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { useEffect, useMemo, useState } from "react"
import { DeviceWebLink } from "@/components/device-web-link"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { pb } from "@/lib/api"
import { $allSystemsById } from "@/lib/stores"
import type { NetworkNodeRecord } from "@/types"

/**
 * Hosts where SNMP runs but no credential worked in discovery (fork addition): they
 * answered SNMPv3 engine discovery, which needs no credentials, but not the communities.
 */

interface NoCredRecord {
	id: string
	system: string
	host: string
	engine_id: string
	maker: string
	mac: string
	via: string
	first_seen: number
	last_seen: number
}

export function NoCredentialList({
	nodes: given,
	onSelect,
}: {
	/** the Nodes table, if the page has it; otherwise the nodes of the listed hosts are loaded */
	nodes?: NetworkNodeRecord[] | null
	onSelect?: (n: NetworkNodeRecord) => void
}) {
	const { t } = useLingui()
	const systems = useStore($allSystemsById)
	const [list, setList] = useState<NoCredRecord[] | null>(null)
	const [configured, setConfigured] = useState<Set<string>>(new Set())
	const [loaded, setLoaded] = useState<NetworkNodeRecord[] | null>(null)
	const nodes = given ?? loaded

	// no Nodes table given: load the nodes of the listed hosts, for their MAC, maker and port
	useEffect(() => {
		if (given !== undefined || !list?.length) return
		const ips = [...new Set(list.map((r) => r.host))].slice(0, 100)
		const filter = ips.map((ip) => pb.filter("ip = {:ip}", { ip })).join(" || ")
		pb.collection<NetworkNodeRecord>("network_nodes")
			.getFullList({ filter, requestKey: "snmp-nocred-nodes" })
			.then(setLoaded)
			.catch(() => setLoaded([]))
	}, [given, list])

	useEffect(() => {
		const load = async () => {
			try {
				const [recs, devs] = await Promise.all([
					pb.collection<NoCredRecord>("snmp_no_credential").getFullList({ sort: "host", requestKey: "snmp-nocred" }),
					pb.collection<{ host: string; system: string }>("snmp_devices").getFullList({
						fields: "host,system",
						requestKey: "snmp-nocred-devs",
					}),
				])
				setConfigured(new Set(devs.map((d) => `${d.system}|${d.host.toLowerCase()}`)))
				setList(recs)
			} catch {
				setList([])
			}
		}
		load()
		const i = setInterval(load, 60_000)
		return () => clearInterval(i)
	}, [])

	// the node for each address, for its MAC, maker and port
	const byIp = useMemo(() => {
		const m = new Map<string, NetworkNodeRecord>()
		for (const n of nodes ?? []) {
			if (n.ip) m.set(`${n.system}|${n.ip}`, n)
			for (const x of n.ips ?? []) if (!m.has(`${n.system}|${x.ip}`)) m.set(`${n.system}|${x.ip}`, n)
		}
		return m
	}, [nodes])

	// a host that became a polled device is done
	const shown = useMemo(
		() => (list ?? []).filter((r) => !configured.has(`${r.system}|${r.host.toLowerCase()}`)),
		[list, configured]
	)
	if (!shown.length) return null

	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6 mt-4">
			<CardHeader className="p-0 mb-4">
				<CardTitle className="mb-2 flex items-center gap-2">
					<span className="size-2.5 rounded-full bg-orange-500" />
					<Trans>SNMP runs, but the community didn't work</Trans>
				</CardTitle>
				<CardDescription>
					<Trans>
						These hosts answered an SNMPv3 engine discovery during SNMP discovery, so they run SNMP, but none of the
						communities or users tried were accepted. Add the right community in Discover, or set it on the device.
					</Trans>
				</CardDescription>
			</CardHeader>
			<div className="overflow-x-auto border rounded-md">
				<table className="w-full text-sm">
					<thead>
						<tr className="border-b text-left [&>th]:px-3 [&>th]:py-2 [&>th]:font-medium [&>th]:text-muted-foreground [&>th]:whitespace-nowrap">
							<th>
								<Trans>Address</Trans>
							</th>
							<th>
								<Trans>SNMP engine</Trans>
							</th>
							<th>
								<Trans>Node</Trans>
							</th>
							<th>
								<Trans>Switch / port</Trans>
							</th>
							<th>
								<Trans>Agent</Trans>
							</th>
							<th className="text-end!">
								<Trans>Last tried</Trans>
							</th>
						</tr>
					</thead>
					<tbody>
						{shown.map((r) => {
							const n = byIp.get(`${r.system}|${r.host}`)
							return (
								<tr key={r.id} className="border-b last:border-0 align-top [&>td]:px-3 [&>td]:py-2">
									<td className="font-mono text-xs whitespace-nowrap">
										<DeviceWebLink host={r.host} />
									</td>
									<td>
										<div>{r.maker || t`Unknown maker`}</div>
										<div className="font-mono text-[0.7rem] text-muted-foreground break-all">{r.engine_id}</div>
									</td>
									<td>
										{n && onSelect ? (
											<button type="button" className="text-start hover:underline" onClick={() => onSelect(n)}>
												<span className="font-mono text-xs">{n.mac}</span>
												{n.vendor && <span className="block text-xs text-muted-foreground">{n.vendor}</span>}
											</button>
										) : n ? (
											<>
												<span className="font-mono text-xs">{n.mac}</span>
												{n.vendor && <span className="block text-xs text-muted-foreground">{n.vendor}</span>}
											</>
										) : r.mac ? (
											<span className="font-mono text-xs">{r.mac}</span>
										) : null}
									</td>
									<td className="text-muted-foreground whitespace-nowrap">
										{n?.device_name}
										{n?.port && ` · ${n.port}`}
									</td>
									<td className="text-muted-foreground whitespace-nowrap">{systems[r.system]?.name ?? ""}</td>
									<td className="text-end text-muted-foreground whitespace-nowrap">
										{new Date(r.last_seen).toLocaleString()}
									</td>
								</tr>
							)
						})}
					</tbody>
				</table>
			</div>
		</Card>
	)
}
