import { Trans, useLingui } from "@lingui/react/macro"
import { CheckIcon, CopyIcon, LoaderCircleIcon, RefreshCwIcon, TriangleAlertIcon } from "lucide-react"
import { type CSSProperties, useCallback, useEffect, useMemo, useState } from "react"
import { Button } from "@/components/ui/button"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { type AnsiStyle, plainText, renderAnsi } from "@/lib/ansi"
import { pb } from "@/lib/api"
import type { SystemRecord } from "@/types"

/**
 * System information of a system's host (fork addition): fastfetch's output as it
 * shows in a terminal, and the agent's own summary of the host.
 */

interface SysInfo {
	fastfetch: boolean
	output?: string
	version?: string
	facts: { k: string; v: string }[] | null
	error?: string
}

function cssOf(s: AnsiStyle): CSSProperties {
	const fg = s.inverse ? (s.bg ?? "#1e1e1e") : s.fg
	const bg = s.inverse ? (s.fg ?? "#e5e5e5") : s.bg
	return {
		color: fg,
		background: bg,
		fontWeight: s.bold ? 700 : undefined,
		opacity: s.dim ? 0.7 : undefined,
		fontStyle: s.italic ? "italic" : undefined,
		textDecoration: s.underline ? "underline" : undefined,
	}
}

export function SystemInfoSheet({
	system,
	open,
	setOpen,
}: {
	system: SystemRecord
	open: boolean
	setOpen: (open: boolean) => void
}) {
	const { t } = useLingui()
	const [info, setInfo] = useState<SysInfo | null>(null)
	const [error, setError] = useState("")
	const [loading, setLoading] = useState(false)
	const [copied, setCopied] = useState(false)

	const load = useCallback(async () => {
		setLoading(true)
		setError("")
		try {
			setInfo(await pb.send<SysInfo>("/api/beszel/system-info", { query: { system: system.id } }))
		} catch (e) {
			const x = e as { response?: { message?: string }; message?: string }
			setError(x?.response?.message || x?.message || String(e))
		} finally {
			setLoading(false)
		}
	}, [system.id])

	useEffect(() => {
		if (open) load()
	}, [open, load])

	const rows = useMemo(() => (info?.output ? renderAnsi(info.output) : []), [info?.output])

	const copy = async () => {
		const text = rows.length
			? plainText(rows)
			: (info?.facts ?? []).map((f) => `${f.k}: ${f.v}`).join("\n")
		try {
			await navigator.clipboard.writeText(text)
			setCopied(true)
			setTimeout(() => setCopied(false), 1500)
		} catch {
			// clipboard blocked (plain http): nothing to do
		}
	}

	return (
		<Sheet open={open} onOpenChange={setOpen}>
			<SheetContent className="w-full sm:max-w-4xl overflow-y-auto p-4 sm:p-6">
				<SheetHeader className="p-0 mb-3">
					<SheetTitle>
						<Trans>System information</Trans> · {system.name}
					</SheetTitle>
					<SheetDescription>
						{info?.fastfetch ? (
							<Trans>From fastfetch on the agent's host{info.version ? ` (${info.version})` : ""}.</Trans>
						) : (
							<Trans>The host the agent runs on.</Trans>
						)}
					</SheetDescription>
				</SheetHeader>

				<div className="flex gap-2 mb-3">
					<Button variant="outline" size="sm" className="h-8" onClick={load} disabled={loading}>
						{loading ? (
							<LoaderCircleIcon className="size-4 me-1.5 animate-spin" />
						) : (
							<RefreshCwIcon className="size-4 me-1.5" />
						)}
						<Trans>Refresh</Trans>
					</Button>
					{info && (
						<Button variant="outline" size="sm" className="h-8" onClick={copy}>
							{copied ? <CheckIcon className="size-4 me-1.5" /> : <CopyIcon className="size-4 me-1.5" />}
							{copied ? t`Copied` : t`Copy as text`}
						</Button>
					)}
				</div>

				{error && (
					<p className="text-sm text-red-600 dark:text-red-400 flex items-start gap-1.5 mb-3">
						<TriangleAlertIcon className="size-4 shrink-0 mt-0.5" />
						{error}
					</p>
				)}
				{!info && !error && <LoaderCircleIcon className="animate-spin size-6 opacity-60 mx-auto my-10" />}

				{rows.length > 0 && (
					// a terminal: always dark, whatever the theme, so fastfetch's colours read as meant
					<div className="rounded-lg bg-[#1e1e1e] text-[#e5e5e5] p-4 overflow-x-auto mb-4 shadow-inner">
						<pre className="font-mono text-[0.78rem] leading-[1.3] w-max">
							{rows.map((line, i) => (
								<div key={i} className="min-h-[1.3em] whitespace-pre">
									{line.map((s, j) => (
										<span key={j} style={cssOf(s.style)}>
											{s.text}
										</span>
									))}
								</div>
							))}
						</pre>
					</div>
				)}

				{info && !info.fastfetch && (
					<p className="text-sm text-muted-foreground mb-3">
						{info.error ? (
							<>{info.error}. </>
						) : (
							<Trans>fastfetch isn't installed on this host. </Trans>
						)}
						<Trans>
							Install it (<code className="text-xs">fastfetch</code> package) for the full view, or re-run the
							agent installer, which adds it where the system packages it.
						</Trans>
					</p>
				)}

				{info?.facts && info.facts.length > 0 && (
					<>
						{info.fastfetch && (
							<h3 className="font-medium mb-2">
								<Trans>Agent summary</Trans>
							</h3>
						)}
						<dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1.5 text-sm">
							{info.facts.map((f) => (
								<div key={f.k} className="contents">
									<dt className="text-muted-foreground whitespace-nowrap">{f.k}</dt>
									<dd className="break-words">{f.v}</dd>
								</div>
							))}
						</dl>
					</>
				)}
			</SheetContent>
		</Sheet>
	)
}
