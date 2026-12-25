import { memo } from "react"
import { copyToClipboard, getHubURL } from "@/lib/utils"
import { DropdownMenuContent, DropdownMenuItem } from "./ui/dropdown-menu"

/**
 * Songololo: the hub serves its own agent installer and agent binaries, so the
 * install command works from any machine that can reach the hub.
 */
export function agentInstallCommand(port = "45876", publicKey: string, token: string) {
	const hub = getHubURL().replace(/\/$/, "")
	// sudo only when it exists (root shells on minimal systems often have none)
	return `curl -fsSL "${hub}/api/beszel/agent/install.sh" -o /tmp/songololo-install-agent.sh && $(command -v sudo) sh /tmp/songololo-install-agent.sh -p "${port}" -k "${publicKey}" -t "${token}" -url "${hub}"`
}

export function copyLinuxCommand(port = "45876", publicKey: string, token: string) {
	copyToClipboard(agentInstallCommand(port, publicKey, token))
}

/** Same command, but also stops and disables an upstream beszel-agent on that machine */
export function copyLinuxReplaceCommand(port = "45876", publicKey: string, token: string) {
	copyToClipboard(`${agentInstallCommand(port, publicKey, token)} -r`)
}

/**
 * For a PowerShell window opened as administrator. The script is saved first, so it can be
 * read, and run by Windows PowerShell whatever the window is.
 */
export function agentWindowsCommand(port = "45876", publicKey: string, token: string) {
	const hub = getHubURL().replace(/\/$/, "")
	const tls = hub.startsWith("https:") ? "[Net.ServicePointManager]::SecurityProtocol = 'Tls12'; " : ""
	return `& { $ErrorActionPreference = 'Stop'; ${tls}$f = "$env:TEMP\\songololo-install-agent.ps1"; Invoke-WebRequest -UseBasicParsing '${hub}/api/beszel/agent/install.ps1' -OutFile $f; powershell -NoProfile -ExecutionPolicy Bypass -File $f -Port '${port}' -Key '${publicKey}' -Token '${token}' -Url '${hub}' }`
}

export function copyWindowsCommand(port = "45876", publicKey: string, token: string) {
	copyToClipboard(agentWindowsCommand(port, publicKey, token))
}

export function copyWindowsReplaceCommand(port = "45876", publicKey: string, token: string) {
	copyToClipboard(agentWindowsCommand(port, publicKey, token).replace(/ }$/, " -Replace }"))
}

/** Settings for a manual install (see INSTALL.md): /etc/songololo-agent.env */
export function copyAgentEnv(port = "45876", publicKey: string, token: string) {
	copyToClipboard(`KEY="${publicKey}"\nTOKEN="${token}"\nHUB_URL="${getHubURL()}"\nLISTEN="${port}"\n`)
}

export interface DropdownItem {
	text: string
	onClick?: () => void
	url?: string
	icons?: React.ComponentType<React.SVGProps<SVGSVGElement>>[]
}

export const InstallDropdown = memo(({ items }: { items: DropdownItem[] }) => {
	return (
		<DropdownMenuContent align="end">
			{items.map((item, index) => {
				const className = "cursor-pointer flex items-center gap-1.5"
				return item.url ? (
					<DropdownMenuItem key={index} asChild>
						<a href={item.url} className={className} target="_blank" rel="noopener noreferrer">
							{item.text}{" "}
							{item.icons?.map((Icon, iconIndex) => (
								<Icon key={iconIndex} className="size-4" />
							))}
						</a>
					</DropdownMenuItem>
				) : (
					<DropdownMenuItem key={index} onClick={item.onClick} className={className}>
						{item.text}{" "}
						{item.icons?.map((Icon, iconIndex) => (
							<Icon key={iconIndex} className="size-4" />
						))}
					</DropdownMenuItem>
				)
			})}
		</DropdownMenuContent>
	)
})
