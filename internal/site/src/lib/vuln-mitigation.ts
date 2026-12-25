/** what the hub knows about a CVE (internal/hub/cve_info.go) */
export interface CveInfo {
	summary?: string
	fixed?: string[]
	last?: string[]
	solution?: string
	rejected?: boolean
}

/** how to limit exposure when an update isn't possible, by service */
const EXPOSURE: [RegExp, string][] = [
	[/telnet/i, "Disable Telnet; use SSH."],
	[/ssh|dropbear/i, "Limit SSH to management addresses."],
	[/snmp/i, "Limit SNMP to the poller's address; use SNMPv3."],
	[/smb|samba|netbios|microsoft-ds/i, "Block SMB from other networks."],
	[/rdp|ms-wbt/i, "Allow RDP only through a VPN."],
	[/ftp/i, "Disable FTP; use SFTP."],
	[/mysql|maria|postgres|redis|mongo|mssql|ms-sql/i, "Allow only the application servers to reach the database."],
	[/dns|domain|dnsmasq|bind/i, "Answer DNS for internal clients only."],
	[/http|apache|nginx|lighttpd|iis|boa|goahead|jetty|tomcat|php/i, "Limit the web interface to management addresses."],
]

/** the product name of "OpenSSH 7.4 (protocol 2.0)" */
export function productName(service?: string) {
	return (service ?? "").split(/\s+v?\d/)[0].trim()
}

/** short advice: the fixing version when the CVE record names one, and how to limit exposure */
export function mitigation(info: CveInfo | undefined, service?: string): string {
	const product = productName(service) || "the affected software"
	const exposure = EXPOSURE.find(([re]) => re.test(service ?? ""))?.[1] ?? "Limit access to this port to the hosts that need it."
	if (info?.rejected) return "None needed: this CVE was withdrawn."
	const parts: string[] = []
	if (info?.fixed?.length) parts.push(`Update ${product} to ${info.fixed.join(" / ")} or later.`)
	else if (info?.last?.length) parts.push(`Update ${product} to a version after ${info.last.join(" / ")}.`)
	else if (info?.solution) parts.push(info.solution)
	else parts.push(`Update ${product} or the device firmware to the latest version.`)
	parts.push(exposure)
	return parts.join(" ")
}
