import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { MessageSquareIcon, MessageSquareTextIcon } from "lucide-react"
import { useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog"
import { Textarea } from "@/components/ui/textarea"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { useToast } from "@/components/ui/use-toast"
import { isReadOnlyUser } from "@/lib/api"
import { $comments, COMMENT_MAX, saveComment, startComments } from "@/lib/comments"
import { cn } from "@/lib/utils"

/**
 * A comment on a node or interface (fork addition): green with the comment on hover when
 * there is one, grey with "Add" when not; a click adds or edits it.
 */
export function CommentButton({ commentKey, system, label }: { commentKey: string; system: string; label: string }) {
	const { t } = useLingui()
	const { toast } = useToast()
	const comments = useStore($comments)
	const c = comments[commentKey]
	const [open, setOpen] = useState(false)
	const [text, setText] = useState("")
	const [busy, setBusy] = useState(false)
	const readOnly = isReadOnlyUser()

	useEffect(() => startComments(), [])
	useEffect(() => {
		if (open) setText(c?.text ?? "")
	}, [open, c?.text])

	const save = async (value: string) => {
		setBusy(true)
		try {
			await saveComment(commentKey, system, value)
			setOpen(false)
		} catch (e) {
			toast({ variant: "destructive", title: t`Couldn't save the comment`, description: String((e as Error)?.message ?? e) })
		} finally {
			setBusy(false)
		}
	}

	const Icon = c ? MessageSquareTextIcon : MessageSquareIcon
	return (
		<>
			<Tooltip>
				<TooltipTrigger asChild>
					<button
						type="button"
						className={cn(
							"inline-flex align-middle rounded p-0.5 hover:bg-muted",
							c ? "text-green-600 dark:text-green-500" : "text-muted-foreground/50 hover:text-muted-foreground"
						)}
						aria-label={c ? t`Comment: ${c.text}` : t`Add a comment`}
						onClick={(e) => {
							e.stopPropagation()
							if (!readOnly || c) setOpen(true)
						}}
					>
						<Icon className="size-3.5" />
					</button>
				</TooltipTrigger>
				<TooltipContent className="max-w-xs whitespace-normal">
					{c ? (
						<>
							<div>{c.text}</div>
							{c.by && <div className="opacity-70 text-[0.7rem] mt-0.5">{c.by}</div>}
						</>
					) : readOnly ? (
						<Trans>No comment</Trans>
					) : (
						<Trans>Add</Trans>
					)}
				</TooltipContent>
			</Tooltip>
			<Dialog open={open} onOpenChange={setOpen}>
				<DialogContent onClick={(e) => e.stopPropagation()}>
					<DialogHeader>
						<DialogTitle>{c ? <Trans>Comment on {label}</Trans> : <Trans>Add a comment to {label}</Trans>}</DialogTitle>
						<DialogDescription>
							<Trans>Up to {COMMENT_MAX} characters, seen by everyone who can see this system.</Trans>
						</DialogDescription>
					</DialogHeader>
					<Textarea
						value={text}
						maxLength={COMMENT_MAX}
						rows={3}
						autoFocus
						disabled={readOnly}
						onChange={(e) => setText(e.target.value)}
						onKeyDown={(e) => {
							if (e.key === "Enter" && !e.shiftKey) {
								e.preventDefault()
								save(text)
							}
						}}
					/>
					<div className="text-xs text-muted-foreground text-end tabular-nums">
						{text.length} / {COMMENT_MAX}
					</div>
					<DialogFooter className="gap-2">
						{c && !readOnly && (
							<Button variant="outline" className="me-auto text-red-600" disabled={busy} onClick={() => save("")}>
								<Trans>Delete</Trans>
							</Button>
						)}
						<Button variant="outline" onClick={() => setOpen(false)}>
							<Trans>Cancel</Trans>
						</Button>
						{!readOnly && (
							<Button disabled={busy || text.trim() === (c?.text ?? "")} onClick={() => save(text)}>
								<Trans>Save</Trans>
							</Button>
						)}
					</DialogFooter>
				</DialogContent>
			</Dialog>
		</>
	)
}
