import { Trans, useLingui } from "@lingui/react/macro"
import { useEffect, useMemo, useState } from "react"
import { pb } from "@/lib/api"
import { parseAddress } from "@/lib/routes"
import { deviceTypeLabels } from "@/lib/snmp"
import { type Address, factsOf, formatNet, formatValue, lastOf, type Net, sizeOf } from "@/lib/subnet"
import { cn, copyToClipboard, formatRelativeTime } from "@/lib/utils"

/** The addresses of a network and which of them the hub has seen (fork addition; internal/hub/subnet.go). */

/** a network that an agent is in, or a /24 in which addresses are known */
export interface SeenNetwork {
	net: string
	agents?: { system: string; name: string; ip: string; port: string }[]
	known: number
	/** only inside a host, like that of its containers */
	inside?: boolean
}

export interface SubnetHost {
	ip: string
	name?: string
	type?: string
	vendor?: string
	mac?: string
	seen?: number
	/** it is polled */
	device?: boolean
	/** it is the host of an agent */
	agent?: boolean
	value: bigint
}

/** what the hub knows, for IPv4 networks of /16 and smaller; undefined for others and until it is there */
export function useSubnetHosts(net?: Net, networks?: SeenNetwork[]) {
	const [got, setGot] = useState<{ key: string; hosts?: SubnetHost[] }>({ key: "" })
	const key = net && net.bits === 32 && net.prefix >= 16 ? formatNet(net) : ""
	useEffect(() => {
		if (!key) return
		let left = false
		// dragging the slider passes many
		const wait = setTimeout(() => {
			pb.send<Omit<SubnetHost, "value">[]>("/api/beszel/tools/subnet", { query: { net: key }, requestKey: null })
				.then((list) => !left && setGot({ key, hosts: list.map((h) => ({ ...h, value: parseAddress(h.ip)?.value ?? -1n })) }))
				.catch(() => !left && setGot({ key }))
		}, 200)
		return () => {
			left = true
			clearTimeout(wait)
		}
	}, [key])
	// the agents know their neighbours, not themselves
	const hosts = useMemo(() => {
		if (got.key !== key || !got.hosts || !net) return
		const all = new Map(got.hosts.map((h) => [h.value, h]))
		for (const a of networks?.flatMap((n) => n.agents ?? []) ?? []) {
			const value = parseAddress(a.ip)
			if (value?.bits !== 32 || value.value < net.value || value.value > lastOf(net)) continue
			all.set(value.value, { ...all.get(value.value), ip: a.ip, name: a.name, value: value.value, agent: true })
		}
		return [...all.values()].sort((a, b) => (a.value < b.value ? -1 : 1))
	}, [got, key, networks, net])
	return { hosts, failed: !!key && got.key === key && !got.hosts }
}

export function SubnetMap({ net, address, hosts, failed, pick }: { net: Net; address?: Address; hosts?: SubnetHost[]; failed: boolean; pick: (n: Net) => void }) {
	const { t } = useLingui()
	const [over, setOver] = useState<number>()
	const byValue = useMemo(() => new Map(hosts?.map((h) => [h.value, h])), [hosts])
	const facts = factsOf(net)
	const tiles = net.prefix < 22
	const count = tiles ? 2 ** (24 - net.prefix) : Number(sizeOf(net))
	// per /24 when there are too many addresses to draw
	const perTile = useMemo(() => {
		const n = new Array<number>(tiles && net.prefix >= 16 ? count : 0).fill(0)
		if (n.length) for (const h of hosts ?? []) n[Number((h.value - net.value) >> 8n)]++
		return n
	}, [hosts, tiles, count, net])
	const unseen = useMemo(() => {
		if (!hosts) return
		for (let v = facts.first; v <= facts.last; v++) if (!byValue.has(v)) return v
	}, [hosts, byValue, facts.first, facts.last])

	if (net.bits !== 32) return null
	const title = (
		<h3 className="font-medium">
			<Trans>Seen by the hub</Trans>
		</h3>
	)
	if (net.prefix < 16) {
		return (
			<div className="mt-6">
				{title}
				<p className="text-sm text-muted-foreground">
					<Trans>From /16 on, this shows which addresses the hub knows.</Trans>
				</p>
			</div>
		)
	}
	const at = over === undefined ? undefined : net.value + BigInt(over)
	const h = at === undefined ? undefined : byValue.get(at)
	return (
		<div className="mt-6">
			<div className="mb-2 flex flex-wrap items-baseline gap-x-4 gap-y-1 min-h-6">
				{title}
				<span className="text-sm text-muted-foreground tabular-nums">
					{failed ? (
						<Trans>The hub can't be reached</Trans>
					) : !hosts ? null : at !== undefined && !tiles ? (
						<span className="text-foreground">
							<span className="font-medium">{formatValue(at, 32)}</span>
							{h ? (
								<>
									{" · "}
									{[h.name, h.agent && t`agent`, h.type && deviceTypeLabels[h.type]?.(), h.vendor, h.mac, h.seen && formatRelativeTime(Math.max(0, (Date.now() - h.seen) / 1000))].filter(Boolean).join(" · ")}
								</>
							) : (
								<span className="text-muted-foreground"> · {at === facts.broadcast ? t`Broadcast` : at === net.value && facts.broadcast !== undefined ? t`Network` : t`not seen`}</span>
							)}
						</span>
					) : (
						<>
							<Trans>
								{hosts.length} of {Number(facts.usable).toLocaleString()} addresses are known
							</Trans>
							{unseen !== undefined && facts.usable > 1n && (
								<>
									{" · "}
									<Trans>the first that was never seen is</Trans>{" "}
									<button type="button" className="cursor-pointer font-medium text-foreground underline-offset-2 hover:underline" onClick={() => copyToClipboard(formatValue(unseen, 32))}>
										{formatValue(unseen, 32)}
									</button>
								</>
							)}
						</>
					)}
				</span>
			</div>
			{tiles ? (
				<div className="grid gap-1 grid-cols-[repeat(auto-fill,minmax(7.5rem,1fr))] max-h-72 overflow-y-auto">
					{perTile.map((n, i) => {
						const tile = { bits: 32 as const, prefix: 24, value: net.value + (BigInt(i) << 8n) }
						return (
							<button
								key={i}
								type="button"
								onClick={() => pick(tile)}
								className="cursor-pointer rounded border px-2 py-1 text-start text-xs tabular-nums hover:ring-2 hover:ring-ring"
								style={{ background: n ? `color-mix(in srgb, #16a34a ${15 + Math.min(60, (n / 254) * 100)}%, transparent)` : undefined }}
							>
								<div className="font-medium">{formatNet(tile)}</div>
								<div className={n ? "" : "text-muted-foreground"}>{n ? t`${n} known` : t`none`}</div>
							</button>
						)
					})}
				</div>
			) : (
				<>
					{/* biome-ignore lint/a11y/noStaticElementInteractions: only shows what each address is */}
					<div className={cn("grid gap-0.5 grid-cols-16 sm:grid-cols-32", count > 32 && "xl:grid-cols-64")} onMouseLeave={() => setOver(undefined)}>
						{Array.from({ length: count }, (_, i) => {
							const v = net.value + BigInt(i)
							const x = byValue.get(v)
							const edge = facts.broadcast !== undefined && (i === 0 || v === lastOf(net))
							return (
								<button
									key={i}
									type="button"
									tabIndex={-1}
									aria-label={`${formatValue(v, 32)}${x?.name ? ` ${x.name}` : ""}`}
									onMouseEnter={() => setOver(i)}
									onClick={() => copyToClipboard(formatValue(v, 32))}
									className={cn(
										"h-4 cursor-pointer rounded-[3px] hover:ring-2 hover:ring-ring",
										x?.agent ? "bg-violet-600 dark:bg-violet-500" : x?.device ? "bg-blue-600 dark:bg-blue-500" : x ? "bg-green-600 dark:bg-green-500" : edge ? "bg-muted-foreground/40" : "border border-muted-foreground/25",
										v === address?.value && "ring-2 ring-amber-500"
									)}
								/>
							)
						})}
					</div>
					<div className="mt-1.5 flex flex-wrap gap-x-5 text-xs text-muted-foreground">
						{(
							[
								["bg-violet-600 dark:bg-violet-500", t`agent`],
								["bg-blue-600 dark:bg-blue-500", t`polled device`],
								["bg-green-600 dark:bg-green-500", t`seen in an ARP table`],
								["border border-muted-foreground/40", t`not seen, which doesn't have to mean it is free`],
								["ring-2 ring-inset ring-amber-500", t`the address you typed`],
							] as const
						).map(([c, text]) => (
							<span key={text} className="inline-flex items-center gap-1.5">
								<span className={cn("size-2.5 rounded-[3px]", c)} />
								{text}
							</span>
						))}
					</div>
				</>
			)}
		</div>
	)
}
