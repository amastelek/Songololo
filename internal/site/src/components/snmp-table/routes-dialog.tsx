import { Trans, useLingui } from "@lingui/react/macro"
import { ArrowRightIcon, LoaderCircleIcon, RefreshCwIcon } from "lucide-react"
import { useCallback, useEffect, useMemo, useState } from "react"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { pb } from "@/lib/api"
import { best, filterRoutes, parseAddress, protocolOf, type Route, routesFor } from "@/lib/routes"
import { cn } from "@/lib/utils"

/** The routing table of a router, read from it now, with a search (fork addition). */

interface Answer {
	routes: Route[]
	total: number
	cut?: boolean
	canAsk?: boolean
	ms: number
	known: Record<string, { name: string }>
}

const SHOWN = 300

export function RoutesDialog({ device, name, open, setOpen }: { device: string; name: string; open: boolean; setOpen: (open: boolean) => void }) {
	const { t } = useLingui()
	const [table, setTable] = useState<Answer | null>(null)
	const [error, setError] = useState("")
	const [loading, setLoading] = useState(false)
	const [text, setText] = useState("")
	// of a table that is too large to have here: what the device says about one address
	const [asked, setAsked] = useState<{ address: string; answer?: Answer; error?: string } | null>(null)

	const ask = useCallback(
		(find = "") => pb.send<Answer>(`/api/beszel/snmp/device/${device}/routes`, { method: "POST", body: { find }, requestKey: null }),
		[device]
	)
	const why = (e: unknown) => {
		const x = e as { response?: { message?: string }; message?: string }
		return x.response?.message || x.message || String(e)
	}
	const load = useCallback(async () => {
		setLoading(true)
		setError("")
		try {
			setTable(await ask())
		} catch (e) {
			setError(why(e))
		} finally {
			setLoading(false)
		}
	}, [ask])
	useEffect(() => {
		if (!open) return
		setTable(null)
		setText("")
		load()
	}, [open, load])

	const address = parseAddress(text) ? text.trim() : ""
	const remote = !!address && !!table?.cut && !!table.canAsk
	useEffect(() => {
		setAsked(null)
		if (!remote) return
		let left = false
		const wait = setTimeout(() => {
			ask(address)
				.then((answer) => !left && setAsked({ address, answer }))
				.catch((e) => !left && setAsked({ address, error: why(e) }))
		}, 500)
		return () => {
			left = true
			clearTimeout(wait)
		}
	}, [remote, address, ask])

	const known = { ...table?.known, ...asked?.answer?.known }
	const nameOf = (ip: string) => known[ip]?.name
	// biome-ignore lint/correctness/useExhaustiveDependencies: the names come with the table
	const found = useMemo(() => {
		if (!table) return []
		const a = parseAddress(text)
		return a ? routesFor(table.routes, a) : filterRoutes(table.routes, text, nameOf)
	}, [table, text])
	const list = remote ? (asked?.answer?.routes ?? []) : found
	const taken = address ? best(list) : []

	const via = (r: Route) =>
		r.type === 2 || r.type === 5 ? (
			<span className="text-red-600 dark:text-red-400">{r.type === 5 ? t`dropped` : t`rejected`}</span>
		) : r.via ? (
			<>
				{r.via}
				{nameOf(r.via) && <span className="text-muted-foreground"> · {nameOf(r.via)}</span>}
			</>
		) : (
			<span className="text-muted-foreground">
				<Trans>directly connected</Trans>
			</span>
		)

	return (
		<Dialog open={open} onOpenChange={setOpen}>
			<DialogContent className="max-w-4xl max-h-[90vh] grid-rows-[auto_auto_1fr] overflow-hidden">
				<DialogHeader>
					<DialogTitle>
						<Trans>Routing table</Trans> · {name}
					</DialogTitle>
					<DialogDescription>
						{table ? (
							table.cut ? (
								<Trans>
									The first {table.routes.length} of {table.total > table.routes.length ? table.total : t`many`} routes. An address is looked up on the
									device itself.
								</Trans>
							) : (
								<Trans>
									{table.routes.length} routes, read from the device in {table.ms} ms
								</Trans>
							)
						) : (
							<Trans>Read from the device over SNMP.</Trans>
						)}
					</DialogDescription>
				</DialogHeader>
				<div className="grid gap-3 min-w-0">
					<div className="flex gap-2">
						<Input
							autoFocus
							className="h-9"
							value={text}
							onChange={(e) => setText(e.target.value)}
							placeholder={t`An IP address to see its route, or a network, next hop, interface or protocol`}
							aria-label={t`Search the routing table`}
							spellCheck={false}
							autoCapitalize="none"
						/>
						<Button variant="outline" size="icon" className="size-9 shrink-0" onClick={load} disabled={loading} title={t`Read it again`} aria-label={t`Read it again`}>
							{loading ? <LoaderCircleIcon className="size-4 animate-spin" /> : <RefreshCwIcon className="size-4" />}
						</Button>
					</div>
					{error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
					{asked?.error && <p className="text-sm text-red-600 dark:text-red-400">{asked.error}</p>}
					{address &&
						table &&
						(remote && !asked ? (
							<LoaderCircleIcon className="size-4 animate-spin opacity-60" />
						) : taken.length > 0 ? (
							<div className="rounded-md border border-green-600/40 bg-green-600/10 px-3 py-2 text-sm">
								{taken.map((r, i) => (
									<div key={i} className="flex flex-wrap items-center gap-1.5">
										<span className="font-medium">{address}</span>
										<ArrowRightIcon className="size-3.5 text-green-600 dark:text-green-400" />
										<span>{via(r)}</span>
										<span className="text-muted-foreground">
											{r.ifName && `· ${r.ifName} `}· {r.dest} · {protocolOf(r)}
										</span>
									</div>
								))}
							</div>
						) : (
							!asked?.error && (
								<p className="text-sm text-amber-600 dark:text-amber-400">
									<Trans>The device has no route to {address}.</Trans>
								</p>
							)
						))}
				</div>
				<div className="overflow-auto min-h-40">
					{!table && loading && <LoaderCircleIcon className="mx-auto my-10 size-6 animate-spin opacity-60" />}
					{table && table.routes.length === 0 && (
						<p className="text-sm text-muted-foreground">
							<Trans>This device doesn't give its routing table over SNMP.</Trans>
						</p>
					)}
					{list.length > 0 && (
						<table className="w-full text-sm tabular-nums">
							<thead className="sticky top-0 bg-card text-muted-foreground text-xs">
								<tr className="text-start [&>th]:py-1.5 [&>th]:pe-4 [&>th]:text-start [&>th]:font-medium">
									<th>
										<Trans>Network</Trans>
									</th>
									<th>
										<Trans>Next hop</Trans>
									</th>
									<th>
										<Trans>Interface</Trans>
									</th>
									<th>
										<Trans>Protocol</Trans>
									</th>
									<th className="text-end!">
										<Trans>Metric</Trans>
									</th>
								</tr>
							</thead>
							<tbody>
								{list.slice(0, SHOWN).map((r, i) => (
									<tr key={i} className={cn("border-t [&>td]:py-1.5 [&>td]:pe-4 align-top", taken.includes(r) && "font-medium")}>
										<td className="whitespace-nowrap">
											{r.dest}
											{/\/0$/.test(r.dest) && <span className="text-muted-foreground font-normal"> · {t`default`}</span>}
										</td>
										<td>{via(r)}</td>
										<td>{r.ifName || (r.if ? `#${r.if}` : "")}</td>
										<td>{protocolOf(r)}</td>
										<td className="text-end">{r.metric < 0 ? "" : r.metric}</td>
									</tr>
								))}
							</tbody>
						</table>
					)}
					{list.length > SHOWN && (
						<p className="py-2 text-xs text-muted-foreground">
							<Trans>and {list.length - SHOWN} more; search to narrow it down</Trans>
						</p>
					)}
					{table && table.routes.length > 0 && !address && list.length === 0 && (
						<p className="text-sm text-muted-foreground">
							<Trans>Nothing in the table matches.</Trans>
						</p>
					)}
				</div>
			</DialogContent>
		</Dialog>
	)
}
