/** What Shodan knows about the public addresses of the agents (fork addition; internal/hub/public_findings.go). */

export interface PublicFinding {
	ip: string
	agents: string[]
	/** agent; speedtest: of an earlier speed test; host: the address the hub connects to */
	from: string
	at: number
	/** null: Shodan has nothing on it */
	host: {
		ports: number[]
		hostnames: string[]
		cpes: string[]
		tags: string[]
		vulns: { id: string; cvss?: number; epss?: number; kev?: boolean; summary?: string }[]
		total: number
		unrated?: boolean
	} | null
	error?: string
}
export interface PublicFindings {
	findings: PublicFinding[]
	unknown: { name: string; error: string }[]
}

const PORTS: Record<number, string> = {
	22: "SSH", 25: "SMTP", 53: "DNS", 80: "HTTP", 110: "POP3", 123: "NTP", 143: "IMAP", 179: "BGP", 443: "HTTPS", 465: "SMTPS", 500: "IPsec", 587: "SMTP", 993: "IMAPS", 995: "POP3S",
	1194: "OpenVPN", 1701: "L2TP", 1723: "PPTP", 4500: "IPsec", 8080: "HTTP", 8090: "HTTP", 8443: "HTTPS", 45876: "Songololo agent", 51820: "WireGuard",
}
/** what shouldn't be open to everyone: no encryption, often attacked, or meant for the inside */
const RISKY: Record<number, string> = {
	21: "FTP", 23: "Telnet", 69: "TFTP", 111: "RPC", 135: "Windows RPC", 137: "NetBIOS", 139: "NetBIOS", 161: "SNMP", 389: "LDAP", 445: "SMB", 502: "Modbus", 554: "RTSP camera", 623: "IPMI", 873: "rsync",
	1433: "SQL Server", 1521: "Oracle", 1883: "MQTT", 2049: "NFS", 2375: "Docker", 3306: "MySQL", 3389: "Remote Desktop", 5432: "PostgreSQL", 5900: "VNC", 6379: "Redis", 8291: "Winbox", 8728: "MikroTik API",
	9200: "Elasticsearch", 11211: "Memcached", 27017: "MongoDB", 37777: "Dahua camera", 47808: "BACnet",
}
export function portNames(ports: number[]) {
	const normal: string[] = []
	const risky: string[] = []
	for (const p of [...ports].sort((a, b) => a - b)) {
		if (RISKY[p]) risky.push(`${p} ${RISKY[p]}`)
		else normal.push(PORTS[p] ? `${p} ${PORTS[p]}` : String(p))
	}
	return { normal, risky }
}

export interface Software {
	/** "openssh 7.4" */
	text: string
	name: string
}
/** from cpe:/a:openbsd:openssh:7.4 or cpe:2.3:a:openbsd:openssh:7.4:* */
export function softwareOf(cpes: string[]): Software[] {
	const out = new Map<string, Software>()
	for (const cpe of cpes) {
		const [, , product, version] = cpe.replace(/^cpe:(\/|2\.3:)/, "").split(":")
		if (!product) continue
		const name = decodeURIComponent(product.replace(/%(?![0-9a-f]{2})/gi, "%25")).replace(/_/g, " ")
		const v = version && !/^[*-]$/.test(version) ? version : ""
		const text = v ? `${name} ${v}` : name
		out.set(text, { text, name })
	}
	// "nginx" says nothing beside "nginx 1.18"
	const all = [...out.values()]
	return all.filter((s) => s.text !== s.name || !all.some((x) => x !== s && x.name === s.name))
}

/** the software that a description is about, when it names one of these */
export function softwareFor(summary: string, software: Software[]): string | undefined {
	const s = summary.toLowerCase()
	return software.find((x) => s.includes(x.name))?.text
}
