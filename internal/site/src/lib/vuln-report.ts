import jsPDF from "jspdf"
import autoTable from "jspdf-autotable"
import { pb } from "@/lib/api"
import { type CveInfo, mitigation } from "@/lib/vuln-mitigation"
import type { NetworkNodeRecord } from "@/types"

// Vulnerability report PDF (fork addition): the top vulnerabilities the node scans found on
// each node, what each one is and what to do about it.

type RGB = [number, number, number]
const INK: RGB = [23, 23, 23]
const MUTED: RGB = [110, 110, 110]
const HEAD: RGB = [240, 240, 240]

interface Vuln {
	id: string
	cvss: number
	type?: string
	exploit?: boolean
	port?: number
	proto?: string
	service?: string
	url?: string
}
interface ScanRecord {
	mac: string
	ip: string
	vulns: number
	max_cvss: number
	scanned: number
	state: { result?: { vulns?: Vuln[] | null } } | null
}

/** the PDF's built-in font only has Latin-1 characters */
export function plain(s: string) {
	return s
		.replace(/[\u2018\u2019\u201a]/g, "'")
		.replace(/[\u201c\u201d\u201e]/g, '"')
		.replace(/[\u2010-\u2015\u2212]/g, "-")
		.replace(/\u2026/g, "...")
		.replace(/[\u2190-\u21ff]/g, "->")
		.replace(/\u2265/g, ">=")
		.replace(/\u2264/g, "<=")
		.replace(/[^\n\x20-\x7e\u00a0-\u00ff]/g, "")
}

function severity(cvss: number): { label: string; color: RGB } {
	if (cvss >= 9) return { label: "Critical", color: [185, 28, 28] }
	if (cvss >= 7) return { label: "High", color: [194, 65, 12] }
	if (cvss >= 4) return { label: "Medium", color: [161, 98, 7] }
	return { label: "Low", color: [71, 85, 105] }
}

const isCve = (id: string) => /^CVE-\d{4}-\d{4,7}$/i.test(id)

/** looks the CVEs up in small batches; returns what was found and why anything is missing */
async function lookUp(ids: string[], progress: (done: number, total: number) => void) {
	const info: Record<string, CveInfo> = {}
	let error = ""
	const size = 40
	for (let i = 0; i < ids.length && !error; i += size) {
		progress(i, ids.length)
		try {
			const r = await pb.send<{ info: Record<string, CveInfo>; error?: string }>("/api/beszel/cve-info", {
				method: "POST",
				body: { ids: ids.slice(i, i + size) },
				requestKey: null,
			})
			Object.assign(info, r.info)
			error = r.error ?? ""
		} catch (e) {
			error = (e as Error)?.message || "request failed"
		}
	}
	return { info, error }
}

/**
 * Creates and downloads the report for the given nodes. Returns a warning when descriptions
 * are missing, or throws when there is nothing to report.
 */
export async function generateVulnReport(
	nodes: NetworkNodeRecord[],
	progress: (text: string) => void,
	filter = ""
): Promise<string> {
	const [scans, devices] = await Promise.all([
		pb.collection<ScanRecord>("node_scans").getFullList({
			filter: "vulns > 0",
			fields: "mac,ip,vulns,max_cvss,scanned,state",
			batch: 200,
			requestKey: null,
		}),
		pb
			.collection<{ name: string; host: string }>("snmp_nodes")
			.getFullList({ fields: "name,host", requestKey: null })
			.catch(() => []),
	])
	const nodeByMac = new Map(nodes.map((n) => [n.mac, n]))
	const nameByHost = new Map(devices.map((d) => [d.host, d.name]))
	const rows = scans
		.filter((s) => nodeByMac.has(s.mac))
		.map((s) => ({
			scan: s,
			node: nodeByMac.get(s.mac) as NetworkNodeRecord,
			top: [...(s.state?.result?.vulns ?? [])].sort((a, b) => b.cvss - a.cvss),
		}))
		.sort((a, b) => b.scan.max_cvss - a.scan.max_cvss || b.scan.vulns - a.scan.vulns || a.scan.ip.localeCompare(b.scan.ip, undefined, { numeric: true }))
	if (rows.length === 0) throw new Error("no nodes with known vulnerabilities")

	const ids = [...new Set(rows.flatMap((r) => r.top.map((v) => v.id.toUpperCase()).filter(isCve)))]
	const { info, error } = await lookUp(ids, (done, total) => progress(`${done} / ${total}`))
	const missing = ids.filter((id) => !info[id]?.summary && !info[id]?.rejected).length
	progress("PDF")

	const describe = (v: Vuln) => {
		const i = info[v.id.toUpperCase()]
		if (i?.rejected) return "This CVE was withdrawn."
		if (i?.summary) return plain(i.summary)
		if (isCve(v.id)) return "No description available."
		return `Public exploit entry${v.type ? ` (${v.type})` : ""} for this service version.`
	}
	const advise = (v: Vuln) => plain(mitigation(info[v.id.toUpperCase()], v.service))

	const doc = new jsPDF({ unit: "pt", format: "a4", orientation: "landscape" })
	const W = doc.internal.pageSize.getWidth()
	const H = doc.internal.pageSize.getHeight()
	const M = 36
	const lastY = () => (doc as unknown as { lastAutoTable: { finalY: number } }).lastAutoTable.finalY

	doc.setFont("helvetica", "bold").setFontSize(20).setTextColor(...INK)
	doc.text("Vulnerability report", M, 52)
	doc.setFont("helvetica", "normal").setFontSize(10).setTextColor(...MUTED)
	doc.text(plain(`Songololo · ${new Date().toLocaleString()}${filter ? ` · filter: ${filter}` : ""}`), M, 68)

	const bySeverity = (min: number, max: number) => rows.filter((r) => r.scan.max_cvss >= min && r.scan.max_cvss < max).length
	doc.setFontSize(11).setTextColor(...INK)
	doc.text(
		`${rows.length} nodes with known vulnerabilities, by their highest score: ${bySeverity(9, 11)} critical, ${bySeverity(7, 9)} high, ${bySeverity(4, 7)} medium, ${bySeverity(0, 4)} low.`,
		M,
		92
	)
	doc.setFontSize(9).setTextColor(...MUTED)
	const note = doc.splitTextToSize(
		"Findings are matched on the version each service reports. Linux distributions often fix a flaw without changing that version, so check the installed package or firmware before acting. Up to five vulnerabilities are listed per node, highest CVSS first. Descriptions and fixed versions come from the CVE records at cve.org; the advice on limiting access is general.",
		W - 2 * M
	)
	doc.text(note, M, 108)
	let y = 108 + note.length * 11

	// what fixes the most: each vulnerability once, by score and by how many nodes have it
	const all = new Map<string, { v: Vuln; nodes: number }>()
	for (const r of rows) {
		for (const v of new Map(r.top.map((x) => [x.id, x])).values()) {
			const cur = all.get(v.id)
			if (cur) cur.nodes++
			else all.set(v.id, { v, nodes: 1 })
		}
	}
	const first = [...all.values()]
		.sort((a, b) => b.v.cvss - a.v.cvss || Number(b.v.exploit ?? 0) - Number(a.v.exploit ?? 0) || b.nodes - a.nodes)
		.slice(0, 10)

	const table = (head: string[], body: (string | number)[][], scoreCol: number, startY: number, widths: number[], links: (string | undefined)[]) =>
		autoTable(doc, {
			startY,
			head: [head],
			body,
			rowPageBreak: "avoid",
			styles: { fontSize: 8, cellPadding: 3.5, textColor: INK, overflow: "linebreak", valign: "top" },
			headStyles: { fillColor: HEAD, textColor: INK, fontStyle: "bold" },
			alternateRowStyles: { fillColor: [251, 251, 251] },
			columnStyles: Object.fromEntries(widths.map((w, i) => [i, { cellWidth: w }])),
			margin: { left: M, right: M, top: M, bottom: 34 },
			didParseCell: (d) => {
				if (d.section !== "body") return
				if (d.column.index === scoreCol) {
					d.cell.styles.textColor = severity(Number.parseFloat(String(d.cell.raw))).color
					d.cell.styles.fontStyle = "bold"
				}
				if (d.column.index === 0) d.cell.styles.fontStyle = "bold"
			},
			didDrawCell: (d) => {
				const url = links[d.row.index]
				if (d.section === "body" && d.column.index === 0 && url)
					doc.link(d.cell.x, d.cell.y, d.cell.width, d.cell.height, { url })
			},
		})
	const link = (v: Vuln) => (isCve(v.id) ? `https://www.cve.org/CVERecord?id=${v.id.toUpperCase()}` : v.url)
	const score = (v: Vuln) => `${v.cvss.toFixed(1)}\n${severity(v.cvss).label}${v.exploit ? "\nexploit" : ""}`

	doc.setFont("helvetica", "bold").setFontSize(13).setTextColor(...INK)
	doc.text("Fix first", M, y + 20)
	table(
		["Vulnerability", "CVSS", "Nodes", "What it is", "Mitigation"],
		first.map(({ v, nodes }) => [plain(v.id), score(v), nodes, describe(v), advise(v)]),
		1,
		y + 28,
		[104, 52, 40, 318, W - 2 * M - 514],
		first.map(({ v }) => link(v))
	)

	doc.addPage()
	y = M
	doc.setFont("helvetica", "bold").setFontSize(13).setTextColor(...INK)
	doc.text("By node", M, y + 8)
	y += 26
	for (const { scan, node, top } of rows) {
		// keep a node's heading with at least its first row
		if (y > H - 130) {
			doc.addPage()
			y = M + 8
		}
		const name = nameByHost.get(scan.ip)
		const title = plain([name, scan.ip, node.vendor].filter(Boolean).join(" · "))
		doc.setFont("helvetica", "bold").setFontSize(11).setTextColor(...INK).text(title, M, y)
		doc.setFont("helvetica", "normal").setFontSize(8.5).setTextColor(...MUTED)
		const place = node.device_name ? ` · on ${node.device_name}${node.port ? ` ${node.port}` : ""}` : ""
		const count = scan.vulns > top.length ? `top ${top.length} of ${scan.vulns} known vulnerabilities` : `${scan.vulns} known vulnerabilities`
		doc.text(plain(`${node.mac}${place} · ${count} · scanned ${new Date(scan.scanned).toLocaleDateString()}`), M, y + 12)
		if (top.length === 0) {
			doc.text("The details of this scan are not stored; scan the node again.", M, y + 26)
			y += 46
			continue
		}
		table(
			["Vulnerability", "CVSS", "Service", "What it is", "Mitigation"],
			top.map((v) => [
				plain(v.id),
				score(v),
				plain([v.service, v.port ? `${v.proto || "tcp"}/${v.port}` : ""].filter(Boolean).join("\n")),
				describe(v),
				advise(v),
			]),
			1,
			y + 18,
			[104, 52, 104, 274, W - 2 * M - 534],
			top.map(link)
		)
		y = lastY() + 26
	}

	const pages = doc.getNumberOfPages()
	for (let p = 1; p <= pages; p++) {
		doc.setPage(p).setFont("helvetica", "normal").setFontSize(8).setTextColor(...MUTED)
		doc.text(`Page ${p} of ${pages}`, W - M, H - 16, { align: "right" })
		doc.text("Songololo vulnerability report", M, H - 16)
	}
	doc.save(`songololo-vulnerabilities-${new Date().toISOString().slice(0, 10)}.pdf`)
	if (missing === 0) return ""
	return `${missing} of ${ids.length} CVEs have no description${error ? `: ${error}` : ""}`
}
