import { Trans, useLingui } from "@lingui/react/macro"
import { ActivityIcon, ExternalLinkIcon, PlusIcon, TriangleAlertIcon, XIcon } from "lucide-react"
import { type FormEvent, memo, useCallback, useEffect, useState } from "react"
import { Songololo } from "@/components/tools/songololo"
import { Button } from "@/components/ui/button"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { toast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"
import { cn } from "@/lib/utils"

/** Public status pages of EishUp (fork addition), which the hub reads once a minute (internal/hub/statuspage). */

interface Component {
	name: string
	status: string
	up90?: number
	up30?: number
	days: { date: string; text: string }[]
}
interface StatusPage {
	name: string
	about?: string
	status: string
	updated: string
	components: Component[]
	incidents: { kind: string; name: string; at: string; result: string }[]
}
interface Result {
	url: string
	page?: StatusPage
	read?: number
	error?: string
}

type Level = "good" | "warn" | "bad" | "none"
const DOT: Record<Level, string> = { good: "bg-green-500", warn: "bg-amber-500", bad: "bg-red-500", none: "bg-muted-foreground/40" }
const TEXT: Record<Level, string> = {
	good: "text-green-600 dark:text-green-500",
	warn: "text-amber-600 dark:text-amber-400",
	bad: "text-red-600 dark:text-red-500",
	none: "text-muted-foreground",
}
function levelOf(status: string): Level {
	const s = status.toLowerCase()
	if (/outage|down/.test(s)) return /partial/.test(s) ? "warn" : "bad"
	if (/operational/.test(s)) return "good"
	return s ? "warn" : "none"
}
const dayLevel = (text: string): Level => (text === "no data" ? "none" : text === "no downtime" ? "good" : "bad")
const order: Record<Level, number> = { bad: 0, warn: 1, none: 2, good: 3 }

export function StatusTool() {
	const { t } = useLingui()
	const [got, setGot] = useState<{ pages: Result[]; canEdit: boolean }>()
	const [problem, setProblem] = useState("")
	const [adding, setAdding] = useState(false)
	const [text, setText] = useState("")
	const [busy, setBusy] = useState(false)

	const load = useCallback(
		() =>
			pb
				.send<{ pages: Result[]; canEdit: boolean }>("/api/beszel/tools/status", { requestKey: "status-pages" })
				.then((r) => {
					setGot(r)
					setProblem("")
				})
				.catch((e) => !e?.isAbort && setProblem(t`The hub can't be reached.`)),
		[t]
	)
	useEffect(() => {
		load()
		const i = setInterval(() => !document.hidden && load(), 60_000)
		const seen = () => !document.hidden && load()
		document.addEventListener("visibilitychange", seen)
		return () => {
			clearInterval(i)
			document.removeEventListener("visibilitychange", seen)
		}
	}, [load])

	async function save(urls: string[]) {
		setBusy(true)
		try {
			await pb.send("/api/beszel/tools/settings", { method: "PUT", body: { statusPages: urls } })
			await load()
			setAdding(false)
			setText("")
		} catch (e) {
			const x = e as { response?: { message?: string }; message?: string }
			toast({ title: t`Failed to save settings`, description: x?.response?.message || x?.message, variant: "destructive" })
		} finally {
			setBusy(false)
		}
	}
	const urls = got?.pages.map((p) => p.url) ?? []
	const add = (e: FormEvent) => {
		e.preventDefault()
		if (text.trim()) save([...urls, text.trim()])
	}

	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 mb-4">
				<div className="flex flex-wrap items-start gap-3">
					<div>
						<CardTitle className="mb-1 flex items-center gap-2">
							<ActivityIcon className="size-5 text-muted-foreground" />
							<Trans>Status pages</Trans>
						</CardTitle>
						<CardDescription>
							<Trans>
								Public status pages of{" "}
								<a href="https://eishup.africa" target="_blank" rel="noopener noreferrer" className="underline underline-offset-2">
									EishUp
								</a>
								, read every minute. Hover over a day for its downtime, or over a name for its incidents.
							</Trans>
						</CardDescription>
					</div>
					{got?.canEdit && urls.length > 0 && !adding && (
						<Button variant="outline" size="icon" className="ms-auto size-9" onClick={() => setAdding(true)} title={t`Add a status page`} aria-label={t`Add a status page`}>
							<PlusIcon className="size-4" />
						</Button>
					)}
				</div>
			</CardHeader>
			{problem && (
				<p className="mb-3 flex items-center gap-2 text-sm text-amber-600 dark:text-amber-400">
					<TriangleAlertIcon className="size-4 shrink-0" />
					{problem}
				</p>
			)}
			{!got && !problem && <Songololo />}
			{got && !urls.length && !got.canEdit && (
				<p className="text-sm text-muted-foreground">
					<Trans>There are none yet. An admin can add one here.</Trans>
				</p>
			)}
			{got?.canEdit && (adding || !urls.length) && (
				<form onSubmit={add} className="mb-4 flex flex-wrap gap-2">
					<Input
						className="h-9 flex-1 min-w-64"
						value={text}
						onChange={(e) => setText(e.target.value)}
						placeholder="https://eishup.africa/s/..."
						aria-label={t`Address of the status page`}
						spellCheck={false}
						autoFocus={adding}
					/>
					<Button type="submit" variant="outline" className="h-9" disabled={busy || !text.trim()}>
						<PlusIcon className="size-4 me-1.5" />
						<Trans>Add</Trans>
					</Button>
					{adding && (
						<Button type="button" variant="ghost" className="h-9" onClick={() => setAdding(false)}>
							<Trans>Cancel</Trans>
						</Button>
					)}
					{busy && <Songololo />}
				</form>
			)}
			<div className="grid gap-8">
				{got?.pages.map((r) => (
					<PageView key={r.url} result={r} remove={got.canEdit ? () => save(urls.filter((u) => u !== r.url)) : undefined} />
				))}
			</div>
		</Card>
	)
}

const percent = (v?: number) => (v === undefined ? undefined : `${v.toFixed(2)}%`)

function PageView({ result, remove }: { result: Result; remove?: () => void }) {
	const { t } = useLingui()
	const [over, setOver] = useState("")
	const { page, url, error, read } = result
	const level = !page || error ? "none" : levelOf(page.status)
	const list = page && [...page.components].sort((a, b) => order[levelOf(a.status)] - order[levelOf(b.status)])
	const down = page?.components.filter((c) => levelOf(c.status) !== "good").length ?? 0
	return (
		<div className="min-w-0">
			<div className="mb-3 flex flex-wrap items-center gap-x-3 gap-y-1">
				<span className="relative flex size-3">
					<span className={cn("absolute inline-flex size-full animate-ping rounded-full opacity-60", DOT[level])} />
					<span className={cn("relative inline-flex size-3 rounded-full", DOT[level])} />
				</span>
				<a href={url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1.5 text-lg font-semibold underline-offset-2 hover:underline" title={page?.about}>
					{page?.name || url}
					<ExternalLinkIcon className="size-3.5 text-muted-foreground" />
				</a>
				{page && (
					<span className={cn("text-sm font-medium", TEXT[level])}>
						{page.status}
						{down > 0 && (
							<span className="font-normal">
								{" · "}
								<Trans>
									{down} of {page.components.length} not operational
								</Trans>
							</span>
						)}
					</span>
				)}
				{page?.updated && (
					<span className="text-sm text-muted-foreground tabular-nums">
						<Trans>updated {page.updated}</Trans>
					</span>
				)}
				{remove && (
					<Button variant="ghost" size="icon" className="ms-auto size-7 text-muted-foreground" onClick={remove} title={t`Remove this status page`} aria-label={t`Remove this status page`}>
						<XIcon className="size-4" />
					</Button>
				)}
			</div>
			{error && (
				<p className="mb-3 flex items-start gap-2 text-sm text-amber-600 dark:text-amber-400">
					<TriangleAlertIcon className="size-4 mt-0.5 shrink-0" />
					<span>
						{error}
						{!!read && (
							<>
								{" · "}
								<Trans>this is how it was at {new Date(read).toLocaleTimeString()}</Trans>
							</>
						)}
					</span>
				</p>
			)}
			{page && list && (
				<div className="grid gap-y-6">
					<div className="min-w-0">
						<div className="mb-1 flex items-center gap-3 text-xs text-muted-foreground">
							<span className="w-32 sm:w-44 shrink-0" />
							<span className="flex flex-1 justify-between">
								<span>
									<Trans>90 days ago</Trans>
								</span>
								<span>
									<Trans>today</Trans>
								</span>
							</span>
							<span className="hidden w-14 text-end sm:block">
								<Trans>30 days</Trans>
							</span>
							<span className="w-14 text-end">
								<Trans>90 days</Trans>
							</span>
						</div>
						{list.map((c) => (
							<ComponentRow key={c.name} component={c} setOver={setOver} />
						))}
					</div>
					<div className="min-w-0">
						<div className="mb-2 text-sm font-medium">
							<Trans>Recent incidents</Trans>
						</div>
						{page.incidents.length ? (
							<div className="overflow-x-auto rounded-md border">
								<table className="w-full text-sm">
									<thead>
										<tr className="border-b text-start text-muted-foreground [&>th]:whitespace-nowrap [&>th]:px-3 [&>th]:py-1.5 [&>th]:text-start [&>th]:font-medium">
											<th>
												<Trans>Name</Trans>
											</th>
											<th>
												<Trans>Incident</Trans>
											</th>
											<th>
												<Trans>Started</Trans>
											</th>
											<th>
												<Trans>Resolved after</Trans>
											</th>
										</tr>
									</thead>
									<tbody>
										{page.incidents.map((i, k) => {
											const level = levelOf(i.kind)
											const open = !/^resolved/i.test(i.result)
											return (
												<tr key={k} className={cn("border-b transition-opacity last:border-0 [&>td]:whitespace-nowrap [&>td]:px-3 [&>td]:py-1", over && over !== i.name && "opacity-25")}>
													<td>
														<span className={cn("me-2.5 inline-block size-2 rounded-full align-middle", DOT[level], open && "animate-pulse")} />
														<span className="font-medium">{i.name}</span>
													</td>
													<td className={TEXT[level]}>{i.kind}</td>
													<td className="text-muted-foreground tabular-nums">{i.at}</td>
													<td className={cn("tabular-nums", open && TEXT[level])}>{i.result.replace(/^resolved after /i, "")}</td>
												</tr>
											)
										})}
									</tbody>
								</table>
							</div>
						) : (
							<p className="text-sm text-muted-foreground">
								<Trans>None</Trans>
							</p>
						)}
					</div>
				</div>
			)}
		</div>
	)
}

const ComponentRow = memo(function ComponentRow({ component: c, setOver }: { component: Component; setOver: (name: string) => void }) {
	const { t } = useLingui()
	const level = levelOf(c.status)
	const unknown = <span className="text-muted-foreground">{t`Unknown`}</span>
	return (
		<div className="flex items-center gap-3 py-1 text-sm">
			<button type="button" className="flex w-32 shrink-0 cursor-default items-center gap-2 text-start sm:w-44" onMouseEnter={() => setOver(c.name)} onMouseLeave={() => setOver("")} onFocus={() => setOver(c.name)} onBlur={() => setOver("")} title={`${c.name}: ${c.status || t`Unknown`}`}>
				<span className={cn("size-2.5 shrink-0 rounded-full", DOT[level], level !== "good" && "animate-pulse")} />
				<span className={cn("truncate font-medium", level !== "good" && TEXT[level])}>{c.name}</span>
			</button>
			<div className="flex h-5 min-w-0 flex-1 gap-px" role="img" aria-label={t`Downtime per day`}>
				{c.days.map((d) => {
					const l = dayLevel(d.text)
					return <span key={d.date} title={`${d.date}: ${d.text}`} className={cn("h-full min-w-0 flex-1 rounded-[1px] hover:opacity-60", l === "none" ? "bg-muted-foreground/15" : DOT[l])} />
				})}
			</div>
			<span className="hidden w-14 text-end tabular-nums text-muted-foreground sm:block">{percent(c.up30) ?? unknown}</span>
			<span className="w-14 text-end tabular-nums">{percent(c.up90) ?? unknown}</span>
		</div>
	)
})
