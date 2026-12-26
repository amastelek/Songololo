import { Trans, useLingui } from "@lingui/react/macro"
import { LoaderCircleIcon, RefreshCwIcon, SaveIcon, SendIcon } from "lucide-react"
import { type FormEvent, useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { InputCopy } from "@/components/ui/input-copy"
import { Label } from "@/components/ui/label"
import { Separator } from "@/components/ui/separator"
import { Switch } from "@/components/ui/switch"
import { toast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"

interface OutageSettings {
	enabled: boolean
	url: string
	hours: number
	devices: boolean
	canEdit: boolean
	checked: number
	error: string
	items: number
	showing: number
	list: { title: string; at?: number; shown: boolean }[]
}

const PATH = "/api/beszel/outages/settings"

/** The outage notices in the RAG INFRA line (fork addition). */
export default function OutageFeedSettings() {
	const { t } = useLingui()
	const [st, setSt] = useState<OutageSettings | null>(null)
	const [url, setUrl] = useState("")
	const [hours, setHours] = useState("")
	const [busy, setBusy] = useState(false)

	const show = (r: OutageSettings) => {
		setSt(r)
		setUrl(r.url)
		setHours(String(r.hours))
	}
	useEffect(() => {
		pb.send<OutageSettings>(PATH, { requestKey: null })
			.then(show)
			.catch((e: Error) => toast({ title: t`Error`, description: e.message, variant: "destructive" }))
	}, [])

	async function send(method: "PUT" | "POST", body?: Partial<OutageSettings>) {
		setBusy(true)
		try {
			show(await pb.send<OutageSettings>(PATH, { method, body, requestKey: null }))
			if (body) toast({ title: t`Settings saved` })
		} catch (e) {
			const x = e as { response?: { message?: string }; message?: string }
			toast({ title: t`Failed to save settings`, description: x?.response?.message || x?.message, variant: "destructive" })
		} finally {
			setBusy(false)
		}
	}

	return (
		<div>
			<h3 className="text-xl font-medium mb-2">
				<Trans>Outage notices</Trans>
			</h3>
			<p className="text-sm text-muted-foreground leading-relaxed">
				<Trans>The news feed of your internet provider, in the RAG INFRA line of the landing page. The hub reads it once an hour.</Trans>
			</p>
			<Separator className="my-4" />
			{st && (
				<form
					className="grid gap-5"
					onSubmit={(e: FormEvent) => {
						e.preventDefault()
						send("PUT", { url, hours: Number(hours) })
					}}
				>
					<div className="flex items-center gap-3">
						<Switch
							id="outages-on"
							checked={st.enabled}
							disabled={!st.canEdit || busy}
							onCheckedChange={(enabled) => send("PUT", { enabled })}
						/>
						<Label htmlFor="outages-on">
							<Trans>Show outage notices</Trans>
						</Label>
					</div>
					<div className="flex items-center gap-3">
						<Switch
							id="outages-devices"
							checked={st.devices}
							disabled={!st.canEdit || busy}
							onCheckedChange={(devices) => send("PUT", { devices })}
						/>
						<Label htmlFor="outages-devices">
							<Trans>Also show SNMP devices that go down, come back or restart</Trans>
						</Label>
					</div>
					<div className="grid gap-2">
						<Label htmlFor="outages-url">
							<Trans>Address of the feed (RSS or Atom)</Trans>
						</Label>
						<Input id="outages-url" type="url" required value={url} onChange={(e) => setUrl(e.target.value)} disabled={!st.canEdit} spellCheck={false} />
					</div>
					<div className="grid gap-2">
						<Label htmlFor="outages-hours">
							<Trans>Keep a notice for this many hours</Trans>
						</Label>
						<Input
							id="outages-hours"
							type="number"
							className="w-24"
							min={1}
							max={72}
							required
							value={hours}
							onChange={(e) => setHours(e.target.value)}
							disabled={!st.canEdit}
						/>
						<p className="text-sm text-muted-foreground">
							<Trans>Counted from when the hub first saw it. A notice that is changed shows again.</Trans>
						</p>
					</div>
					{st.enabled && (
						<p className="text-sm">
							{!st.checked ? (
								<Trans>Not read yet.</Trans>
							) : st.error ? (
								<span className="text-red-600 dark:text-red-400">
									{new Date(st.checked).toLocaleString()}: {st.error}
								</span>
							) : (
								<span className="text-muted-foreground">
									<Trans>
										Last read {new Date(st.checked).toLocaleString()}: {st.items} in the feed, {st.showing} in the ticker.
									</Trans>
								</span>
							)}
						</p>
					)}
					{st.canEdit && (
						<div className="flex flex-wrap gap-2">
							<Button type="submit" disabled={busy}>
								{busy ? <LoaderCircleIcon className="size-4 me-1.5 animate-spin" /> : <SaveIcon className="size-4 me-1.5" />}
								<Trans>Save</Trans>
							</Button>
							{st.enabled && (
								<Button type="button" variant="outline" disabled={busy} onClick={() => send("POST")}>
									<RefreshCwIcon className="size-4 me-1.5" />
									<Trans>Read it now</Trans>
								</Button>
							)}
						</div>
					)}
					{st.enabled && !st.error && st.list.length > 0 && (
						<div className="grid gap-1.5">
							<p className="text-sm text-muted-foreground">
								<Trans>In the feed now. "Read it now" and a restart put those of the last 24 hours in the ticker again.</Trans>
							</p>
							<div className="max-h-64 overflow-y-auto rounded-md border text-sm">
								{st.list.map((x, i) => (
									<div key={i} className="flex items-baseline gap-3 border-b px-3 py-1.5 last:border-b-0">
										<span className="w-32 shrink-0 text-xs text-muted-foreground tabular-nums">
											{x.at
												? new Date(x.at).toLocaleString(undefined, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })
												: t`Unknown`}
										</span>
										<span className="min-w-0 flex-1 break-words">{x.title}</span>
										{x.shown && (
											<span className="shrink-0 text-xs text-green-600 dark:text-green-500">
												<Trans>in the ticker</Trans>
											</span>
										)}
									</div>
								))}
							</div>
						</div>
					)}
				</form>
			)}
			{st?.canEdit && <Webhook />}
		</div>
	)
}

interface Hook {
	enabled: boolean
	path: string
	port: number
	host: string
	problem: string
	last: number
	count: number
}
const HOOK = "/api/beszel/outages/hook"

/** where a monitoring service can post its alerts */
function Webhook() {
	const { t } = useLingui()
	const [st, setSt] = useState<Hook | null>(null)
	const [port, setPort] = useState("")
	const [host, setHost] = useState("")
	const [busy, setBusy] = useState(false)

	const show = (r: Hook) => {
		setSt(r)
		setPort(r.port ? String(r.port) : "")
		setHost(r.host)
	}
	useEffect(() => {
		pb.send<Hook>(HOOK, { requestKey: null })
			.then(show)
			.catch(() => {})
	}, [])
	const failed = (e: unknown) => {
		const x = e as { response?: { message?: string }; message?: string }
		toast({ title: t`Error`, description: x?.response?.message || x?.message, variant: "destructive" })
	}
	async function put(body: Record<string, unknown>) {
		setBusy(true)
		try {
			show(await pb.send<Hook>(HOOK, { method: "PUT", body, requestKey: null }))
			toast({ title: t`Settings saved` })
		} catch (e) {
			failed(e)
		} finally {
			setBusy(false)
		}
	}
	if (!st) return null

	const http = `${window.location.origin}${st.path}`
	const https = st.port ? `https://${st.host || window.location.hostname}${st.host || st.port === 443 ? "" : `:${st.port}`}${st.path}` : ""
	async function test() {
		try {
			const r = await fetch(http, {
				method: "POST",
				body: JSON.stringify({ event: "test", title: t`Test of the webhook`, text: t`It works. This is gone from the ticker in 10 minutes.` }),
			})
			if (!r.ok) throw new Error((await r.json()).message)
			toast({ title: t`Sent: it is in the RAG INFRA line for 10 minutes` })
			show(await pb.send<Hook>(HOOK, { requestKey: null }))
		} catch (e) {
			failed(e)
		}
	}
	return (
		<div className="mt-8">
			<h3 className="text-xl font-medium mb-2">
				<Trans>Webhook</Trans>
			</h3>
			<p className="text-sm text-muted-foreground leading-relaxed">
				<Trans>
					A monitoring service can post its alerts here, as JSON with an event (down, degraded, up or test), title, text, monitor ID and link. They
					go in the same line, red while something is down.
				</Trans>
			</p>
			<Separator className="my-4" />
			<form
				className="grid gap-5"
				onSubmit={(e: FormEvent) => {
					e.preventDefault()
					put({ port: Number(port) || 0, host })
				}}
			>
				<div className="flex items-center gap-3">
					<Switch id="hook-on" checked={st.enabled} disabled={busy} onCheckedChange={(enabled) => put({ enabled })} />
					<Label htmlFor="hook-on">
						<Trans>Take alerts</Trans>
					</Label>
				</div>
				{st.enabled && (
					<>
						<div className="grid gap-2">
							<Label htmlFor="hook-http">
								<Trans>URL (over {window.location.protocol === "https:" ? "HTTPS" : "HTTP"}, the hub's own port)</Trans>
							</Label>
							<InputCopy id="hook-http" name="hook-http" value={http} />
						</div>
						{https && (
							<div className="grid gap-2">
								<Label htmlFor="hook-https">
									<Trans>URL (over HTTPS, the port for alerts)</Trans>
								</Label>
								<InputCopy id="hook-https" name="hook-https" value={https} />
								{st.problem && <p className="text-sm text-red-600 dark:text-red-400">{st.problem}</p>}
							</div>
						)}
						<p className="text-sm text-muted-foreground -mt-2">
							<Trans>Keep these to yourself: who has the address can put text in the ticker.</Trans>
						</p>
						<div className="flex flex-wrap gap-4">
							<div className="grid gap-2">
								<Label htmlFor="hook-port">
									<Trans>HTTPS port</Trans>
								</Label>
								<Input
									id="hook-port"
									type="number"
									className="w-28"
									min={0}
									max={65535}
									placeholder={t`Off`}
									value={port}
									onChange={(e) => setPort(e.target.value)}
								/>
							</div>
							<div className="grid gap-2 flex-1 min-w-64">
								<Label htmlFor="hook-host">
									<Trans>Host name on the internet (optional)</Trans>
								</Label>
								<Input
									id="hook-host"
									value={host}
									onChange={(e) => setHost(e.target.value)}
									placeholder="alerts.example.com"
									spellCheck={false}
									autoCapitalize="none"
								/>
							</div>
						</div>
						<p className="text-sm text-muted-foreground leading-relaxed">
							<Trans>
								The HTTPS port (8443 for example) has the webhook and nothing else of the hub. For a service on the internet: point a host name at your
								public address, and forward port 443 there to this port on the hub. The hub then gets a certificate from Let's Encrypt by itself, and by
								filling in the name you accept their terms. Without a name the certificate is self-signed, which most services refuse.
							</Trans>
						</p>
						<p className="text-sm text-muted-foreground">
							{st.count ? (
								<Trans>
									{st.count} received, the last at {new Date(st.last).toLocaleString()}.
								</Trans>
							) : (
								<Trans>Nothing received yet.</Trans>
							)}
						</p>
						<div className="flex flex-wrap gap-2">
							<Button type="submit" disabled={busy}>
								{busy ? <LoaderCircleIcon className="size-4 me-1.5 animate-spin" /> : <SaveIcon className="size-4 me-1.5" />}
								<Trans>Save</Trans>
							</Button>
							<Button type="button" variant="outline" onClick={test}>
								<SendIcon className="size-4 me-1.5" />
								<Trans>Send a test</Trans>
							</Button>
							<Button
								type="button"
								variant="outline"
								disabled={busy}
								onClick={() => window.confirm(t`The old address stops working. Go on?`) && put({ renew: true })}
							>
								<RefreshCwIcon className="size-4 me-1.5" />
								<Trans>New address</Trans>
							</Button>
						</div>
					</>
				)}
			</form>
		</div>
	)
}
