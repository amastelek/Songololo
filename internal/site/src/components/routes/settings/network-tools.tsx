import { Trans, useLingui } from "@lingui/react/macro"
import { LoaderCircleIcon, SaveIcon } from "lucide-react"
import { type FormEvent, useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Separator } from "@/components/ui/separator"
import { toast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"
import { MAX_TARGETS, parseTargets } from "@/lib/nettrace"

interface ToolSettings {
	targets: string[]
	canEdit: boolean
}

/** Settings of the Network tools app (fork addition). */
export default function NetworkToolSettings() {
	const { t } = useLingui()
	const [st, setSt] = useState<ToolSettings | null>(null)
	const [text, setText] = useState("")
	const [saving, setSaving] = useState(false)

	const show = (r: ToolSettings) => {
		setSt(r)
		setText(r.targets.join(", "))
	}
	useEffect(() => {
		pb.send<ToolSettings>("/api/beszel/tools/settings", { requestKey: null })
			.then(show)
			.catch((e: Error) => toast({ title: t`Error`, description: e.message, variant: "destructive" }))
	}, [])

	async function save(e: FormEvent) {
		e.preventDefault()
		setSaving(true)
		try {
			show(await pb.send<ToolSettings>("/api/beszel/tools/settings", { method: "PUT", body: { targets: parseTargets(text) } }))
			toast({ title: t`Settings saved` })
		} catch (e) {
			const x = e as { response?: { message?: string }; message?: string }
			toast({ title: t`Failed to save settings`, description: x?.response?.message || x?.message, variant: "destructive" })
		} finally {
			setSaving(false)
		}
	}

	return (
		<div>
			<h3 className="text-xl font-medium mb-2">
				<Trans>Network tools</Trans>
			</h3>
			<p className="text-sm text-muted-foreground leading-relaxed">
				<Trans>What the tools start with. This is kept on the hub, for all users.</Trans>
			</p>
			<Separator className="my-4" />
			{st && (
				<form onSubmit={save} className="grid gap-4">
					<div className="grid gap-2">
						<Label htmlFor="trace-targets">
							<Trans>Default targets of the traceroute</Trans>
						</Label>
						<Input
							id="trace-targets"
							value={text}
							onChange={(e) => setText(e.target.value)}
							placeholder="8.8.8.8, 1.1.1.1, www.example.com"
							disabled={!st.canEdit}
							spellCheck={false}
							autoCapitalize="none"
						/>
						<p className="text-sm text-muted-foreground">
							<Trans>Up to {MAX_TARGETS} addresses or host names, separated by commas.</Trans>
						</p>
					</div>
					{st.canEdit && (
						<Button type="submit" className="w-fit" disabled={saving}>
							{saving ? <LoaderCircleIcon className="size-4 me-1.5 animate-spin" /> : <SaveIcon className="size-4 me-1.5" />}
							<Trans>Save</Trans>
						</Button>
					)}
				</form>
			)}
		</div>
	)
}
