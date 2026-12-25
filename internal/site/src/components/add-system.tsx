import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { getPagePath } from "@nanostores/router"
import { ChevronDownIcon } from "lucide-react"
import { memo, useEffect, useRef, useState } from "react"
import { Button } from "@/components/ui/button"
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { isReadOnlyUser, pb } from "@/lib/api"
import { SystemStatus } from "@/lib/enums"
import { $publicKey } from "@/lib/stores"
import { $tags, addTags } from "@/lib/tags"
import { cn, generateToken, tokenMap } from "@/lib/utils"
import type { SystemRecord } from "@/types"
import {
	copyAgentEnv,
	copyLinuxCommand,
	copyLinuxReplaceCommand,
	copyWindowsCommand,
	copyWindowsReplaceCommand,
	type DropdownItem,
	InstallDropdown,
} from "./install-dropdowns"
import { $router, basePath, Link, navigate } from "./router"
import { DropdownMenu, DropdownMenuTrigger } from "./ui/dropdown-menu"
import { TuxIcon, WindowsIcon } from "./ui/icons"
import { InputCopy } from "./ui/input-copy"
import { TagInput } from "./tags/tag-input"

// To avoid a refactor of the dialog, we will just keep this function as a "skeleton" for the actual dialog
export function AddSystemDialog({ open, setOpen }: { open: boolean; setOpen: (open: boolean) => void }) {
	const opened = useRef(false)
	if (open) {
		opened.current = true
	}

	if (isReadOnlyUser()) {
		return null
	}

	return (
		<Dialog open={open} onOpenChange={setOpen}>
			{opened.current && <SystemDialog setOpen={setOpen} />}
		</Dialog>
	)
}

/**
 * Token to be used for the next system.
 * Prevents token changing if user copies config, then closes dialog and opens again.
 */
let nextSystemToken: string | null = null

/**
 * SystemDialog component for adding or editing a system.
 * @param {Object} props - The component props.
 * @param {function} props.setOpen - Function to set the open state of the dialog.
 * @param {SystemRecord} [props.system] - Optional system record for editing an existing system.
 */
interface AgentPlatforms {
	platforms: string[]
	dirs: string[]
	installDir: string
}

/** Which agent binaries the hub can serve (Songololo) */
function useAgentPlatforms() {
	const [data, setData] = useState<AgentPlatforms | null>(null)
	useEffect(() => {
		pb.send<AgentPlatforms>("/api/beszel/agent/platforms", { requestKey: null })
			.then(setData)
			.catch(() => {})
	}, [])
	return data
}

export const SystemDialog = ({ setOpen, system }: { setOpen: (open: boolean) => void; system?: SystemRecord }) => {
	const { t } = useLingui()
	const publicKey = useStore($publicKey)
	const port = useRef<HTMLInputElement>(null)
	const [hostValue, setHostValue] = useState(system?.host ?? "")
	const isUnixSocket = hostValue.startsWith("/")
	const agentPlatforms = useAgentPlatforms()
	const noWindows = !!agentPlatforms && !agentPlatforms.platforms.includes("windows/amd64")
	const [token, setToken] = useState(system?.token ?? "")
	const [tags, setTags] = useState<string[]>(system?.tags ?? [])

	useEffect(() => {
		;(async () => {
			// if no system, generate a new token
			if (!system) {
				nextSystemToken ||= generateToken()
				return setToken(nextSystemToken)
			}
			// if system exists,get the token from the fingerprint record
			if (tokenMap.has(system.id)) {
				return setToken(tokenMap.get(system.id)!)
			}
			const { token } = await pb.collection("fingerprints").getFirstListItem(`system = "${system.id}"`, {
				fields: "token",
			})
			tokenMap.set(system.id, token)
			setToken(token)
		})()
	}, [system?.id, nextSystemToken])

	async function handleSubmit(e: SubmitEvent) {
		e.preventDefault()
		const formData = new FormData(e.target as HTMLFormElement)
		const data = Object.fromEntries(formData) as Record<string, any>
		// text left in the tag input counts as a tag
		data.tags = addTags(tags, [data.newTag ?? ""], $tags.get())
		delete data.newTag
		try {
			setOpen(false)
			if (system) {
				// Don't send users on update, or other users of a shared system would be removed
				// Reconnect only if the address changed. It resets alerts and resumes paused systems.
				const addressChanged = data.host !== system.host || (!isUnixSocket && data.port !== String(system.port))
				if (addressChanged) {
					data.status = SystemStatus.Pending
				}
				await pb.collection("systems").update(system.id, data)
			} else {
				const createdSystem = await pb.collection("systems").create({
					...data,
					users: pb.authStore.record!.id,
				})
				await pb.collection("fingerprints").create({
					system: createdSystem.id,
					token,
				})
				// Reset the current token after successful system
				// creation so next system gets a new token
				nextSystemToken = null
			}
			navigate(basePath)
		} catch (e) {
			console.error(e)
		}
	}

	return (
		<DialogContent
			className="w-[90%] sm:w-auto sm:ns-dialog max-w-full rounded-lg"
			onOpenAutoFocus={() => {
				// the dialog stays mounted, so pick up tag changes made since it was last open
				setTags(system?.tags ?? [])
			}}
			onCloseAutoFocus={() => {
				setHostValue(system?.host ?? "")
			}}
		>
			<div>
				<DialogHeader>
					<DialogTitle className="mb-1 pb-1 max-w-100 truncate pr-8">
						{system ? <Trans>Edit System</Trans> : <Trans>Add System</Trans>}
					</DialogTitle>
				</DialogHeader>
				<DialogDescription asChild className="mb-3 leading-relaxed">
					<div>
						<p className="w-0 min-w-full">
							<Trans>
								Add the system, then run the install command on it: as root on Linux, in PowerShell as administrator on
								Windows. It downloads the Songololo agent from this hub, so the machine only needs to reach the hub. Or register agents automatically with a{" "}
								<Link
									onClick={() => setOpen(false)}
									href={getPagePath($router, "settings", { name: "tokens" })}
									className="link"
								>
									universal token
								</Link>
								.
							</Trans>
						</p>
						{agentPlatforms && agentPlatforms.platforms.length === 0 && (
							<p className="w-0 min-w-full mt-2 text-destructive">
								<Trans>
									This hub has no agent binaries to serve yet. On the hub, run{" "}
									<code className="bg-muted px-1 rounded-sm">sh install-hub.sh</code> from the release folder, or copy
									its <code className="bg-muted px-1 rounded-sm">bin/*</code> folders to{" "}
									<code className="bg-muted px-1 rounded-sm">{agentPlatforms.installDir}</code>.
								</Trans>
							</p>
						)}
					</div>
				</DialogDescription>
				<form onSubmit={handleSubmit as any}>
					<div className="grid xs:grid-cols-[auto_1fr] gap-y-3 gap-x-4 items-center mt-1 mb-4">
						<Label htmlFor="name" className="xs:text-end">
							<Trans>Name</Trans>
						</Label>
						<Input id="name" name="name" defaultValue={system?.name} required />
						<Label htmlFor="host" className="xs:text-end">
							<Trans>Host / IP</Trans>
						</Label>
						<Input
							id="host"
							name="host"
							value={hostValue}
							required
							onChange={(e) => {
								setHostValue(e.target.value)
							}}
						/>
						<Label htmlFor="port" className={cn("xs:text-end", isUnixSocket && "hidden")}>
							<Trans>Port</Trans>
						</Label>
						<Input
							ref={port}
							name="port"
							id="port"
							defaultValue={system?.port || "45876"}
							required={!isUnixSocket}
							className={cn(isUnixSocket && "hidden")}
						/>
						<Label htmlFor="pkey" className="xs:text-end whitespace-pre">
							<Trans comment="Use 'Key' if your language requires many more characters">Public Key</Trans>
						</Label>
						<InputCopy value={publicKey} id="pkey" name="pkey" />
						<Label htmlFor="tkn" className="xs:text-end whitespace-pre">
							<Trans>Token</Trans>
						</Label>
						<InputCopy value={token} id="tkn" name="tkn" />
						<Label htmlFor="tags" className="xs:text-end self-start xs:pt-3">
							<Trans>Tags</Trans>
						</Label>
						<TagInput id="tags" name="newTag" value={tags} onChange={setTags} />
					</div>
					<DialogFooter className="flex justify-end gap-x-2 gap-y-3 flex-col mt-5">
						<CopyButton
							text={t`Copy Linux command`}
							icon={<TuxIcon className="size-4" />}
							onClick={async () => copyLinuxCommand(isUnixSocket ? hostValue : port.current?.value, publicKey, token)}
							dropdownItems={[
								{
									text: t`Command that replaces beszel-agent`,
									onClick: async () =>
										copyLinuxReplaceCommand(isUnixSocket ? hostValue : port.current?.value, publicKey, token),
									icons: [TuxIcon],
								},
								{
									text: t`Copy agent settings (env file)`,
									onClick: async () => copyAgentEnv(isUnixSocket ? hostValue : port.current?.value, publicKey, token),
									icons: [TuxIcon],
								},
							]}
						/>
						<CopyButton
							text={t`Copy Windows command`}
							icon={<WindowsIcon className="size-4" />}
							disabled={isUnixSocket || noWindows}
							title={noWindows ? t`This hub has no Windows agent yet. Run install-hub.sh from the release folder on the hub.` : undefined}
							onClick={async () => copyWindowsCommand(port.current?.value, publicKey, token)}
							dropdownItems={[
								{
									text: t`Command that replaces beszel-agent`,
									onClick: async () => copyWindowsReplaceCommand(port.current?.value, publicKey, token),
									icons: [WindowsIcon],
								},
							]}
						/>
						{/* Save */}
						<Button>{system ? <Trans>Save System</Trans> : <Trans>Add System</Trans>}</Button>
					</DialogFooter>
				</form>
			</div>
		</DialogContent>
	)
}

interface CopyButtonProps {
	text: string
	onClick: () => void
	dropdownItems: DropdownItem[]
	icon?: React.ReactElement<any>
	disabled?: boolean
	title?: string
}

const CopyButton = memo((props: CopyButtonProps) => {
	return (
		<div className="flex gap-0 rounded-lg" title={props.title}>
			<Button
				type="button"
				variant="outline"
				onClick={props.onClick}
				disabled={props.disabled}
				className="rounded-e-none dark:border-e-0 grow flex items-center gap-2"
			>
				{props.text} {props.icon}
			</Button>
			<div className="w-px h-full bg-muted"></div>
			<DropdownMenu>
				<DropdownMenuTrigger asChild>
					<Button variant="outline" disabled={props.disabled} className={"px-2 rounded-s-none border-s-0"}>
						<ChevronDownIcon />
					</Button>
				</DropdownMenuTrigger>
				<InstallDropdown items={props.dropdownItems} />
			</DropdownMenu>
		</div>
	)
})
