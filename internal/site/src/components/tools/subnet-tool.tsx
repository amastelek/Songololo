import { Trans, useLingui } from "@lingui/react/macro"
import { ChevronLeftIcon, ChevronRightIcon, CopyIcon, MinusIcon, NetworkIcon, PlusIcon } from "lucide-react"
import { type ReactNode, useEffect, useMemo, useRef, useState } from "react"
import { type SeenNetwork, SubnetMap, useSubnetHosts } from "@/components/tools/subnet-map"
import { SubnetPlan } from "@/components/tools/subnet-plan"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import Slider from "@/components/ui/slider"
import {
	type Address, countText, factsOf, formatNet, formatValue, kindOf, maskValue, type Net, netOf, parseInput, reverseZones, sizeOf,
} from "@/lib/subnet"
import { pb } from "@/lib/api"
import { cn, copyToClipboard } from "@/lib/utils"

/** A subnet calculator (fork addition): the arithmetic is in lib/subnet.ts, all in the browser. */

const KEY = "songololo-subnet"
const FIRST = "10.10.1.40/22"

function stored() {
	try {
		return localStorage.getItem(KEY) || FIRST
	} catch {
		return FIRST
	}
}

export function SubnetTool() {
	const { t } = useLingui()
	const [text, setText] = useState(stored)
	// for an address that comes without one, and while the text can't be read
	const [prefix, setPrefix] = useState(24)
	const [last, setLast] = useState<Address>()

	const parsed = useMemo(() => parseInput(text), [text])
	const address: Address | undefined = parsed?.kind === "net" ? parsed.address : parsed ? parsed.cover : last
	const length = parsed?.kind === "net" ? (parsed.prefix ?? Math.min(parsed.address.bits, parsed.address.bits === 128 && prefix < 33 ? 64 : prefix)) : parsed ? parsed.cover.prefix : prefix
	useEffect(() => {
		if (!parsed) return
		if (parsed.kind === "net") {
			setLast(parsed.address)
			if (parsed.prefix !== undefined) setPrefix(parsed.prefix)
		}
		try {
			localStorage.setItem(KEY, text)
		} catch {}
	}, [parsed, text])

	const value = address?.value
	const bits = address?.bits
	const net = useMemo(() => (value === undefined || !bits ? undefined : netOf({ value, bits }, length)), [value, bits, length])
	const [seen, setSeen] = useState<{ networks: SeenNetwork[]; silent: string[] }>()
	useEffect(() => {
		let left = false
		pb.send<{ networks: SeenNetwork[]; silent: string[] }>("/api/beszel/tools/subnet/networks", { requestKey: null })
			.then((s) => !left && setSeen(s))
			.catch(() => {}) // the calculator does without
		return () => {
			left = true
		}
	}, [])
	const { hosts, failed } = useSubnetHosts(net, seen?.networks)

	/** every control writes the text, so there is one thing that counts */
	const show = (a: Address, p: number) => setText(`${formatValue(a.value, a.bits)}/${p}`)
	const setLength = (p: number) => address && show(address, Math.min(address.bits, Math.max(0, p)))
	const pick = (n: Net) => show(n, n.prefix)

	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-4">
				<CardTitle className="mb-1 flex items-center gap-2">
					<NetworkIcon className="size-5 text-muted-foreground" />
					<Trans>Subnets</Trans>
				</CardTitle>
				<CardDescription>
					<Trans>
						Type an address with a prefix or a mask, a range, or a list of networks to summarise; IPv4 or IPv6. Or click on the bits. Click a result to copy
						it.
					</Trans>
				</CardDescription>
			</CardHeader>

			<div className="flex flex-wrap items-center gap-2">
				<Input
					className="h-11 flex-1 min-w-64 text-lg font-medium tabular-nums"
					value={text}
					onChange={(e) => setText(e.target.value)}
					onKeyDown={(e) => {
						if (e.key !== "ArrowUp" && e.key !== "ArrowDown") return
						e.preventDefault()
						setLength(length + (e.key === "ArrowUp" ? -1 : 1))
					}}
					placeholder="10.10.1.40/22 · 10.10.1.40 255.255.252.0 · 10.0.0.10-50 · 2001:db8::/48"
					aria-label={t`Address and prefix`}
					aria-invalid={!parsed && !!text.trim()}
					spellCheck={false}
					autoCapitalize="none"
				/>
				{address && net && (
					<div className="flex items-center gap-1">
						<Button variant="outline" size="icon" className="size-11" onClick={() => setLength(length - 1)} disabled={length === 0} title={t`Twice as large`} aria-label={t`Twice as large`}>
							<MinusIcon className="size-4" />
						</Button>
						<div className="w-20 text-center text-2xl font-bold tabular-nums">/{length}</div>
						<Button
							variant="outline"
							size="icon"
							className="size-11"
							onClick={() => setLength(length + 1)}
							disabled={length === address.bits}
							title={t`Half as large`}
							aria-label={t`Half as large`}
						>
							<PlusIcon className="size-4" />
						</Button>
					</div>
				)}
			</div>
			{seen && <Seen networks={seen.networks} silent={seen.silent} net={net && formatNet(net)} pick={setText} />}
			{!parsed && text.trim() && (
				<p className="mt-2 text-sm text-amber-600 dark:text-amber-400">
					<Trans>That can't be read as an address, a network, a range or a list yet.</Trans>
				</p>
			)}

			{parsed?.kind === "many" && (
				<div className="mt-3 rounded-md border px-3 py-2.5 text-sm">
					<div className="mb-2 text-muted-foreground">
						{parsed.range ? (
							<Trans>
								{countText(parsed.range[1].value - parsed.range[0].value + 1n)} addresses, which is exactly {parsed.nets.length} networks:
							</Trans>
						) : (
							<Trans>
								{parsed.count} entries come down to {parsed.nets.length} networks:
							</Trans>
						)}
					</div>
					<div className="flex max-h-40 flex-wrap gap-1.5 overflow-y-auto">
						{parsed.nets.slice(0, 300).map((n) => (
							<Chip key={formatNet(n)} onClick={() => pick(n)}>
								{formatNet(n)}
							</Chip>
						))}
					</div>
					<div className="mt-2.5 flex flex-wrap items-center gap-2 text-muted-foreground">
						<Trans>The smallest one that has them all:</Trans>
						<Chip onClick={() => pick(parsed.cover)}>{formatNet(parsed.cover)}</Chip>
						<Button variant="ghost" size="sm" className="h-7" onClick={() => copyToClipboard(parsed.nets.map(formatNet).join("\n"))}>
							<CopyIcon className="size-3.5 me-1.5" />
							<Trans>Copy the list</Trans>
						</Button>
					</div>
				</div>
			)}

			{address && net && (
				<div className={cn(!parsed && "opacity-50")}>
					<Slider
						className="mt-5 mb-4"
						value={[length]}
						min={0}
						max={address.bits}
						step={1}
						onValueChange={(v) => setLength(v[0])}
						aria-label={t`Prefix length`}
					/>
					<BitsView address={address} prefix={length} setPrefix={setLength} show={show} />
					<FactsView address={address} net={net} pick={pick} />
					<SubnetMap net={net} address={parsed?.kind === "many" ? undefined : address} hosts={hosts} failed={failed} pick={pick} />
					<SubnetPlan net={net} hosts={hosts} pick={pick} />
				</div>
			)}
		</Card>
	)
}

/** the networks that the agents are in or know addresses of, to choose one */
function Seen({ networks, silent, net, pick }: { networks: SeenNetwork[]; silent: string[]; net?: string; pick: (net: string) => void }) {
	const { t } = useLingui()
	const [all, setAll] = useState(false)
	const FEW = 14
	if (!networks.length && !silent.length) return null
	return (
		<div className="mt-3 flex flex-wrap items-center gap-1.5 text-sm">
			<span className="me-1 text-muted-foreground">
				<Trans>Seen by the agents</Trans>
			</span>
			{(all ? networks : networks.slice(0, FEW)).map((n) => (
				<button
					key={n.net}
					type="button"
					onClick={() => pick(n.net)}
					className={cn(
						"cursor-pointer rounded border px-2 py-0.5 tabular-nums hover:bg-accent",
						!n.agents && "border-dashed",
						n.inside && "opacity-60",
						n.net === net && "border-blue-500 bg-blue-500/15"
					)}
					title={[
						...(n.agents ?? []).map((a) => `${a.name}: ${a.ip} (${a.port})`),
						n.agents ? "" : t`No agent is in it. The hub knows addresses in this /24; the real mask can be another one.`,
						n.inside ? t`Only inside the host` : "",
						t`${n.known} addresses known`,
					]
						.filter(Boolean)
						.join("\n")}
				>
					<span className="font-medium">{n.net}</span>
					<span className="ms-1.5 text-muted-foreground">
						{n.agents && (n.agents.length > 1 ? `${n.agents[0].name} +${n.agents.length - 1}` : n.agents[0].name)}
						{n.agents && n.known > 0 && " · "}
						{n.known > 0 && n.known}
					</span>
				</button>
			))}
			{networks.length > FEW && (
				<button type="button" className="cursor-pointer px-1 text-muted-foreground underline-offset-2 hover:underline" onClick={() => setAll(!all)}>
					{all ? <Trans>fewer</Trans> : <Trans>{networks.length - FEW} more</Trans>}
				</button>
			)}
			{silent.length > 0 && (
				<span className="text-muted-foreground" title={silent.join(", ")}>
					<Trans>{silent.length} agents can't tell</Trans>
				</span>
			)}
		</div>
	)
}

function Chip({ onClick, children }: { onClick: () => void; children: ReactNode }) {
	return (
		<button type="button" onClick={onClick} className="cursor-pointer rounded border bg-muted/40 px-2 py-0.5 font-medium text-foreground tabular-nums hover:bg-accent">
			{children}
		</button>
	)
}

const NETWORK = "bg-blue-600/80 text-white dark:bg-blue-500/70"
const HOST = "bg-amber-500/25 text-amber-800 dark:text-amber-200"

/** the address in bits: a click moves the border between network and host there, a double click turns a bit */
function BitsView({ address, prefix, setPrefix, show }: { address: Address; prefix: number; setPrefix: (p: number) => void; show: (a: Address, p: number) => void }) {
	const { t } = useLingui()
	// a double click begins with a click, which has moved the border already
	const before = useRef(prefix)
	const v4 = address.bits === 32
	const step = v4 ? 1 : 4
	const group = v4 ? 8 : 16
	const mask = maskValue(prefix, address.bits)
	const hosts = address.bits - prefix
	return (
		<div>
			<div className={cn("flex flex-wrap gap-x-4 gap-y-3", v4 ? "justify-between" : "")}>
				{Array.from({ length: address.bits / group }, (_, g) => {
					const at = BigInt(address.bits - (g + 1) * group)
					const part = (x: bigint) => Number((x >> at) & BigInt((1 << group) - 1))
					const text = (n: number) => (v4 ? String(n) : n.toString(16).padStart(4, "0"))
					return (
						<div key={g} className={v4 ? "flex-1 min-w-60" : ""}>
							<div className={cn("grid gap-0.5", v4 ? "grid-cols-8" : "grid-cols-4")}>
								{Array.from({ length: group / step }, (_, i) => {
									const n = g * group + i * step
									const shift = BigInt(address.bits - n - step)
									const digit = Number((address.value >> shift) & BigInt((1 << step) - 1))
									const inside = n + step <= prefix
									const partly = !inside && n < prefix
									return (
										<button
											key={i}
											type="button"
											className={cn("h-8 cursor-pointer rounded-sm text-sm font-medium tabular-nums transition-colors hover:ring-2 hover:ring-ring", !v4 && "w-8", inside ? NETWORK : partly ? "bg-gradient-to-r from-blue-600/80 to-amber-500/30" : HOST)}
											title={v4 ? t`Bit ${n + 1}: click for /${n + 1}, double click to turn it` : `/${n + step}`}
											onClick={(e) => {
												if (e.detail > 1 && v4) return
												before.current = prefix
												setPrefix(n + step === prefix ? n : n + step)
											}}
											onDoubleClick={() => v4 && show({ ...address, value: address.value ^ (1n << shift) }, before.current)}
										>
											{digit.toString(16)}
										</button>
									)
								})}
							</div>
							{v4 && (
								<div className="mt-1 flex justify-between px-0.5 text-xs tabular-nums">
									<span className="font-medium">{text(part(address.value))}</span>
									<span className="text-muted-foreground" title={t`Of the mask`}>
										{text(part(mask))}
									</span>
								</div>
							)}
						</div>
					)
				})}
			</div>
			<div className="mt-1.5 flex flex-wrap gap-x-5 text-xs text-muted-foreground">
				<span className="inline-flex items-center gap-1.5">
					<span className={cn("size-2.5 rounded-sm", NETWORK)} />
					<Trans>{prefix} bits for the network</Trans>
				</span>
				<span className="inline-flex items-center gap-1.5">
					<span className={cn("size-2.5 rounded-sm", HOST)} />
					<Trans>{hosts} bits for the hosts</Trans>
				</span>
			</div>
		</div>
	)
}

function FactsView({ address, net, pick }: { address: Address; net: Net; pick: (n: Net) => void }) {
	const { t } = useLingui()
	const f = factsOf(net)
	const text = (v: bigint) => formatValue(v, net.bits)
	const size = sizeOf(net)
	const zones = reverseZones(net)
	const place = address.value - net.value
	const hex = `0x${address.value.toString(16).toUpperCase().padStart(net.bits / 4, "0")}`
	const v4 = net.bits === 32
	const list: [string, string, ReactNode?][] = [
		[t`Network`, formatNet(net)],
		...(v4 ? ([[t`Mask`, text(maskValue(net.prefix, 32))], [t`Wildcard`, text(maskValue(net.prefix, 32) ^ 0xffffffffn)]] as [string, string][]) : []),
		[t`First host`, text(f.first)],
		[t`Last host`, text(f.last)],
		...(f.broadcast !== undefined ? ([[t`Broadcast`, text(f.broadcast)]] as [string, string][]) : []),
		[t`Hosts`, countText(f.usable), size !== f.usable ? t`of ${countText(size)} addresses` : undefined],
		[t`Kind`, kindOf(net)],
		[t`Reverse DNS`, zones.first, zones.count > 1 ? t`the first of ${zones.count} zones` : undefined],
		...(v4 ? ([[t`Address as a number`, String(address.value), hex]] as [string, string, string][]) : []),
	]
	const beside = (n: bigint): Net | undefined => {
		const v = net.value + n * size
		return net.prefix > 0 && v >= 0n && v < 1n << BigInt(net.bits) ? { ...net, value: v } : undefined
	}
	const [before, after] = [beside(-1n), beside(1n)]
	return (
		<div className="mt-5">
			<div className="mb-2 flex flex-wrap items-center gap-2 text-sm">
				<span className="text-muted-foreground">
					{size === 1n ? null : place === 0n ? (
						<Trans>{text(address.value)} is the network itself</Trans>
					) : address.value === f.broadcast ? (
						<Trans>{text(address.value)} is the broadcast address</Trans>
					) : (
						<Trans>
							{text(address.value)} is number {countText(place)} in it
						</Trans>
					)}
				</span>
				<span className="ms-auto flex flex-wrap items-center justify-end gap-1">
					<Button variant="ghost" size="sm" className="h-8 tabular-nums" disabled={!before} onClick={() => before && pick(before)} title={t`The network before it`}>
						<ChevronLeftIcon className="size-4 me-0.5" />
						{before && formatNet(before)}
					</Button>
					<Button variant="ghost" size="sm" className="h-8 tabular-nums" disabled={!after} onClick={() => after && pick(after)} title={t`The network after it`}>
						{after && formatNet(after)}
						<ChevronRightIcon className="size-4 ms-0.5" />
					</Button>
					<Button variant="outline" size="sm" className="h-8" onClick={() => copyToClipboard(list.map(([k, v]) => `${k}: ${v}`).join("\n"))}>
						<CopyIcon className="size-3.5 me-1.5" />
						<Trans>Copy all</Trans>
					</Button>
				</span>
			</div>
			<div className={cn("grid gap-px overflow-hidden rounded-md border", v4 ? "grid-cols-2 sm:grid-cols-[repeat(auto-fit,minmax(13rem,1fr))]" : "sm:grid-cols-2 xl:grid-cols-3")}>
				{list.map(([label, value, note]) => (
					<button
						key={label}
						type="button"
						className="group/fact min-w-0 cursor-pointer ring-1 ring-border px-3 py-2 text-start align-top hover:bg-accent"
						onClick={() => copyToClipboard(value)}
						title={t`Copy`}
					>
						<div className="flex items-center justify-between text-xs text-muted-foreground">
							{label}
							<CopyIcon className="size-3 opacity-0 group-hover/fact:opacity-60" />
						</div>
						<div className="font-semibold tabular-nums wrap-anywhere">{value}</div>
						{note && <div className="text-xs text-muted-foreground tabular-nums break-all">{note}</div>}
					</button>
				))}
			</div>
		</div>
	)
}
