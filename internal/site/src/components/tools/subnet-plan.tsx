import { Trans, useLingui } from "@lingui/react/macro"
import { CopyIcon, FileDownIcon, RotateCcwIcon, SplitIcon, UsersIcon } from "lucide-react"
import { useEffect, useMemo, useState } from "react"
import type { SubnetHost } from "@/components/tools/subnet-map"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import {
	countText, factsOf, formatNet, formatValue, joinColumns, joinParts, maskValue, MAX_PARTS, type Net, type Part, parseInput, parseNeeds, planHosts, sizeOf, splitEven, splitPart,
} from "@/lib/subnet"
import { cn, copyToClipboard } from "@/lib/utils"

/** A network split into parts with names (fork addition). A plan is kept in the browser, per network. */

const KEY = "songololo-subnet-plans"
const KEEP = 30
const SHOWN = 256

type Saved = Record<string, { at: number; parts: [string, string, number?, boolean?][] }>

function load(): Saved {
	try {
		return JSON.parse(localStorage.getItem(KEY) ?? "{}") ?? {}
	} catch {
		return {}
	}
}

function read(net: Net): Part[] {
	const found = load()[formatNet(net)]?.parts
	try {
		const parts = found?.map(([text, name, hosts, free]) => {
			const p = parseInput(text)
			if (p?.kind !== "net" || p.prefix === undefined) throw new Error()
			return { net: { ...p.address, prefix: p.prefix }, name, hosts, free }
		})
		if (parts?.length) return parts
	} catch {}
	return [{ net, name: "" }]
}

function write(net: Net, parts: Part[]) {
	const all = load()
	const key = formatNet(net)
	if (parts.length === 1 && !parts[0].name) delete all[key]
	else all[key] = { at: Date.now(), parts: parts.map((p) => [formatNet(p.net), p.name, p.hosts, p.free]) }
	const newest = Object.entries(all).sort((a, b) => b[1].at - a[1].at).slice(0, KEEP)
	try {
		localStorage.setItem(KEY, JSON.stringify(Object.fromEntries(newest)))
	} catch {}
}

const colorOf = (i: number, p: Part) => (p.free ? "transparent" : `hsl(${(210 + i * 47) % 360} 65% 48%)`)

export function SubnetPlan({ net, hosts, pick }: { net: Net; hosts?: SubnetHost[]; pick: (n: Net) => void }) {
	const key = formatNet(net)
	// another network has another plan
	return <Plan key={key} net={net} hosts={hosts} pick={pick} />
}

function Plan({ net, hosts, pick }: { net: Net; hosts?: SubnetHost[]; pick: (n: Net) => void }) {
	const { t } = useLingui()
	const [parts, setParts] = useState(() => read(net))
	const [needs, setNeeds] = useState("")
	const [problem, setProblem] = useState("")
	const [changed, setChanged] = useState(false)
	useEffect(() => {
		if (changed) write(net, parts)
	}, [changed, parts, net])
	const change = (next: Part[]) => {
		setChanged(true)
		setProblem("")
		setParts(next)
	}

	const { prefixes, rows } = useMemo(() => joinColumns(parts.slice(0, SHOWN), net), [parts, net])
	const inUse = useMemo(() => {
		if (!hosts) return
		const n = new Array<number>(parts.length).fill(0)
		let i = 0 // both are in order
		for (const h of hosts) {
			while (i < parts.length - 1 && h.value >= parts[i + 1].net.value) i++
			n[i]++
		}
		return n
	}, [hosts, parts])

	if (net.prefix >= net.bits - 1) return null
	const even = Array.from({ length: 6 }, (_, i) => net.prefix + i + 1).filter((p) => p <= (net.bits === 32 ? 30 : 128))
	const total = sizeOf(net)

	function byHosts() {
		const list = parseNeeds(needs)
		if (!list.length) return setProblem(t`Type a name and a number of hosts for each, like: Cameras 200, Office 120, WAN link 2`)
		const plan = planHosts(net, list)
		if (!plan) return setProblem(t`That doesn't fit in ${formatNet(net)}.`)
		change(plan)
	}
	const table = () =>
		[
			["Network", "Name", ...(net.bits === 32 ? ["Mask"] : []), "First host", "Last host", "Hosts"],
			...parts.map((p) => {
				const f = factsOf(p.net)
				return [formatNet(p.net), p.name, ...(net.bits === 32 ? [formatValue(maskValue(p.net.prefix, 32), 32)] : []), formatValue(f.first, net.bits), formatValue(f.last, net.bits), String(f.usable)]
			}),
		] as string[][]
	function download() {
		// a cell that begins with one of these would be a formula in a spreadsheet
		const csv = table().map((r) => r.map((c) => `"${(/^[=+@-]/.test(c) ? `'${c}` : c).replace(/"/g, '""')}"`).join(",")).join("\r\n")
		const a = document.createElement("a")
		a.href = URL.createObjectURL(new Blob([`\ufeff${csv}`], { type: "text/csv" }))
		a.download = `subnets-${formatNet(net).replace(/[/:]/g, "-")}.csv`
		a.click()
		setTimeout(() => URL.revokeObjectURL(a.href), 1000)
	}

	return (
		<div className="mt-7">
			<div className="mb-2 flex flex-wrap items-center gap-2">
				<h3 className="font-medium me-2">
					<Trans>Plan</Trans>
				</h3>
				<span className="text-sm text-muted-foreground">
					<Trans>Split evenly:</Trans>
				</span>
				{even.map((p) => (
					<Button key={p} variant="outline" size="sm" className="h-8 px-2.5 tabular-nums" onClick={() => change(splitEven(net, p))}>
						{2 ** (p - net.prefix)} × /{p}
					</Button>
				))}
				{parts.length > 1 && (
					<span className="ms-auto flex gap-2">
						<Button variant="ghost" size="sm" className="h-8" onClick={() => change([{ net, name: "" }])}>
							<RotateCcwIcon className="size-3.5 me-1.5" />
							<Trans>Start again</Trans>
						</Button>
						<Button variant="outline" size="sm" className="h-8" onClick={() => copyToClipboard(table().map((r) => r.join("\t")).join("\n"))}>
							<CopyIcon className="size-3.5 me-1.5" />
							<Trans>Copy</Trans>
						</Button>
						<Button variant="outline" size="sm" className="h-8" onClick={download}>
							<FileDownIcon className="size-3.5 me-1.5" />
							CSV
						</Button>
					</span>
				)}
			</div>
			<form
				className="mb-3 flex flex-wrap gap-2"
				onSubmit={(e) => {
					e.preventDefault()
					byHosts()
				}}
			>
				<Input
					className="h-9 flex-1 min-w-64"
					value={needs}
					onChange={(e) => setNeeds(e.target.value)}
					placeholder={t`Or by hosts: Cameras 200, Office 120, WAN link 2`}
					aria-label={t`Names and numbers of hosts`}
				/>
				<Button type="submit" variant="outline" className="h-9">
					<UsersIcon className="size-4 me-1.5" />
					<Trans>Make it fit</Trans>
				</Button>
			</form>
			{problem && <p className="mb-3 text-sm text-amber-600 dark:text-amber-400">{problem}</p>}

			{parts.length > 1 && (
				<div className="mb-3 flex h-7 overflow-hidden rounded-md border" aria-hidden>
					{parts.map((p, i) => (
						<div
							key={formatNet(p.net)}
							className={cn("min-w-0 overflow-hidden border-e border-background/60 last:border-e-0 px-1 text-center text-[0.7rem] leading-7 text-white whitespace-nowrap", p.free && "text-muted-foreground")}
							style={{ width: `${Number((sizeOf(p.net) * 1_000_000n) / total) / 10_000}%`, background: colorOf(i, p) }}
							title={`${formatNet(p.net)}${p.name ? ` · ${p.name}` : p.free ? ` · ${t`free`}` : ""}`}
						>
							{sizeOf(p.net) * 14n >= total ? p.name || (p.free ? t`free` : `/${p.net.prefix}`) : ""}
						</div>
					))}
				</div>
			)}

			<div className="max-h-[34rem] overflow-auto rounded-md border">
				<table className="w-full border-collapse text-sm tabular-nums whitespace-nowrap">
					<thead className="sticky top-0 z-10 bg-card text-xs text-muted-foreground">
						<tr className="[&>th]:px-3 [&>th]:py-2 [&>th]:text-start [&>th]:font-medium">
							<th>
								<Trans>Network</Trans>
							</th>
							<th className="w-full">
								<Trans>Name</Trans>
							</th>
							<th>
								<Trans>Hosts from and to</Trans>
							</th>
							<th className="text-end!">
								<Trans>Hosts</Trans>
							</th>
							{inUse && (
								<th className="text-end!">
									<Trans>Known</Trans>
								</th>
							)}
							<th>
								<Trans>Split</Trans>
							</th>
							{prefixes.length > 0 && (
								<th colSpan={prefixes.length}>
									<Trans>Join</Trans>
								</th>
							)}
						</tr>
					</thead>
					<tbody>
						{parts.slice(0, SHOWN).map((p, i) => {
							const f = factsOf(p.net)
							const canSplit = p.net.prefix < (net.bits === 32 ? 32 : 128) && parts.length < MAX_PARTS
							return (
								<tr key={formatNet(p.net)} className="border-t">
									<td className="px-3 py-1">
										<button type="button" className="inline-flex cursor-pointer items-center gap-2 font-medium underline-offset-2 hover:underline" onClick={() => pick(p.net)} title={t`Look at this one`}>
											<span className={cn("size-2.5 rounded-sm", p.free && "border border-muted-foreground/50")} style={{ background: colorOf(i, p) }} />
											{formatNet(p.net)}
										</button>
									</td>
									<td className="px-1 py-1">
										<input
											className="w-full min-w-32 rounded bg-transparent px-2 py-1 outline-hidden placeholder:text-muted-foreground/50 hover:bg-accent/50 focus:bg-accent/50 focus:ring-1 focus:ring-ring"
											value={p.name}
											maxLength={80}
											placeholder={p.free ? t`free` : t`name`}
											aria-label={t`Name of ${formatNet(p.net)}`}
											onChange={(e) => change(parts.map((x, j) => (j === i ? { ...x, name: e.target.value, free: x.free && !e.target.value } : x)))}
										/>
									</td>
									<td className="px-3 py-1 text-muted-foreground">
										{formatValue(f.first, net.bits)} – {formatValue(f.last, net.bits)}
									</td>
									<td className="px-3 py-1 text-end">
										{p.hosts && <span className="text-muted-foreground">{p.hosts} / </span>}
										{countText(f.usable)}
									</td>
									{inUse && <td className={cn("px-3 py-1 text-end", inUse[i] ? "text-green-600 dark:text-green-500 font-medium" : "text-muted-foreground")}>{inUse[i]}</td>}
									<td className="px-2 py-1">
										<Button
											variant="ghost"
											size="icon"
											className="size-7"
											disabled={!canSplit}
											onClick={() => change(splitPart(parts, p.net))}
											title={t`Split into two of /${p.net.prefix + 1}`}
											aria-label={t`Split ${formatNet(p.net)}`}
										>
											<SplitIcon className="size-3.5" />
										</Button>
									</td>
									{rows[i].map((c, k) =>
										c === undefined ? null : c === null ? (
											<td key={k} className="border-s" />
										) : (
											<td key={k} rowSpan={c.rows} className="border-s p-0 h-px">
												<button
													type="button"
													className="flex h-full min-h-8 w-9 cursor-pointer items-center justify-center text-xs text-muted-foreground hover:bg-accent hover:text-foreground"
													onClick={() => change(joinParts(parts, c.net))}
													title={t`Join into ${formatNet(c.net)}`}
													aria-label={t`Join into ${formatNet(c.net)}`}
												>
													/{prefixes[k]}
												</button>
											</td>
										)
									)}
								</tr>
							)
						})}
					</tbody>
				</table>
			</div>
			{parts.length > SHOWN && (
				<p className="mt-1.5 text-xs text-muted-foreground">
					<Trans>
						The first {SHOWN} of {parts.length}; Copy and CSV have them all.
					</Trans>
				</p>
			)}
			<p className="mt-1.5 text-xs text-muted-foreground">
				<Trans>Plans are kept in this browser, one per network.</Trans>
			</p>
		</div>
	)
}
