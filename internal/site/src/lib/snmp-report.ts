import jsPDF from "jspdf"
import autoTable from "jspdf-autotable"
import { decimalString, secondsToUptimeString } from "@/lib/utils"
import { deviceTypeLabels, formatBps, formatKwh, formatWatts, snmpDeviceType, snmpKind } from "@/lib/snmp"
import { parseLocation } from "@/lib/snmp-location"
import { plain } from "@/lib/vuln-report"
import type { SnmpNodeRecord } from "@/types"

// The SNMP Nodes table as a PDF (fork addition): the devices, order and columns that are on the page.

type RGB = [number, number, number]
const INK: RGB = [23, 23, 23]
const MUTED: RGB = [110, 110, 110]
const HEAD: RGB = [240, 240, 240]
const RED: RGB = [185, 28, 28]
const AMBER: RGB = [161, 98, 7]
const GREEN: RGB = [21, 128, 61]

const statuses: Record<string, string> = { up: "Up", down: "Down", pending: "Pending" }
const percent = (v?: number) => (v === undefined || v === null ? "-" : `${decimalString(v, 1)}%`)

export const placeOf = (n: SnmpNodeRecord) => {
	const l = parseLocation(n.location)
	return l ? [l.building, l.area, l.placement].filter(Boolean).join(", ") : "Not defined"
}
const typeOf = (n: SnmpNodeRecord) => {
	const type = snmpDeviceType(n)
	return (type && deviceTypeLabels[type]?.()) || "Unknown"
}
function device(n: SnmpNodeRecord) {
	const kind = snmpKind(n)
	const type = typeOf(n)
	const first = n.model || kind || "Unknown"
	const second = [type, kind && ![first, type].some((x) => x.toLowerCase() === kind.toLowerCase()) ? kind : ""]
	return [first, second.filter(Boolean).join(" · ")].join("\n")
}

/** by the ids of the table's columns; the arrows of the page aren't in the PDF's font */
const COLUMNS: Record<string, { head: string; right?: boolean; text: (n: SnmpNodeRecord) => string }> = {
	name: { head: "Name", text: (n) => [n.name || n.host, [n.host, ...(n._altHosts ?? [])].join(", ")].join("\n") },
	status: { head: "Status", text: (n) => statuses[n.status] ?? (n.status || "Unknown") },
	kind: { head: "Device", text: device },
	place: { head: "Location", text: placeOf },
	net: { head: "Traffic", right: true, text: (n) => (n.ifTotal ? `in ${formatBps(n.netIn)}\nout ${formatBps(n.netOut)}` : "-") },
	ports: { head: "Ports up", right: true, text: (n) => (n.ifTotal ? `${n.ifUp} / ${n.ifTotal}` : "-") },
	cpu: { head: "CPU", right: true, text: (n) => percent(n.summary?.cpu) },
	memory: { head: "Memory", right: true, text: (n) => percent(n.summary?.mem) },
	temp: { head: "Temp", right: true, text: (n) => (n.summary?.temp === undefined ? "-" : `${decimalString(n.summary.temp, 1)} °C`) },
	power: {
		head: "Power",
		right: true,
		text: (n) => [formatWatts(n.summary?.power), n.summary?.energy === undefined ? "" : formatKwh(n.summary.energy, 0)].filter(Boolean).join("\n"),
	},
	poe: {
		head: "PoE",
		right: true,
		text: (n) => (n.summary?.poeUsed === undefined ? "-" : [formatWatts(n.summary.poeUsed), n.summary.poeBudget === undefined ? "" : `of ${formatWatts(n.summary.poeBudget)}`].filter(Boolean).join("\n")),
	},
	clients: { head: "Clients", right: true, text: (n) => String(n.summary?.clients ?? "-") },
	uptime: { head: "Uptime", right: true, text: (n) => (n.uptime ? secondsToUptimeString(n.uptime) : "-") },
	polled: { head: "Polled", right: true, text: (n) => (n.polled ? new Date(n.polled).toLocaleString().replace(/^(\S+),? /, "$1\n") : "Never") },
}

export interface SnmpReportOptions {
	/** ids of the visible columns, in their order */
	columns: string[]
	/** what the page is narrowed down to, in words */
	filters: string[]
	/** how many devices there are without that */
	total: number
	/** the agent, on its own page */
	agent?: string
}

/** downloads the report of these devices, in this order */
export function generateSnmpReport(nodes: SnmpNodeRecord[], { columns, filters, total, agent }: SnmpReportOptions) {
	const doc = new jsPDF({ unit: "pt", format: "a4", orientation: "landscape" })
	const W = doc.internal.pageSize.getWidth()
	const H = doc.internal.pageSize.getHeight()
	const M = 32
	const lastY = () => (doc as unknown as { lastAutoTable: { finalY: number } }).lastAutoTable.finalY

	doc.setFont("helvetica", "bold").setFontSize(20).setTextColor(...INK)
	doc.text("SNMP nodes", M, 50)
	doc.setFont("helvetica", "normal").setFontSize(10).setTextColor(...MUTED)
	doc.text(plain(["Songololo", new Date().toLocaleString(), agent && `polled by ${agent}`].filter(Boolean).join(" · ")), M, 66)

	const count = (status: string) => nodes.filter((n) => n.status === status).length
	const traffic = nodes.reduce((sum, n) => [sum[0] + (n.netIn || 0), sum[1] + (n.netOut || 0)], [0, 0])
	const power = nodes.reduce((sum, n) => sum + (snmpDeviceType(n) === "pdu" ? (n.summary?.power ?? 0) : 0), 0)
	const others = nodes.length - count("up") - count("down")
	const lines = [
		[
			`${nodes.length}${nodes.length === total ? "" : ` of ${total}`} devices: ${count("up")} up, ${count("down")} down${others ? `, ${others} not polled yet` : ""}.`,
			`Traffic of all interfaces: ${formatBps(traffic[0])} in, ${formatBps(traffic[1])} out.`,
			power ? `Power distribution: ${formatWatts(power)}.` : "",
		]
			.filter(Boolean)
			.join(" "),
	]
	const types = new Map<string, number>()
	for (const n of nodes) types.set(typeOf(n), (types.get(typeOf(n)) ?? 0) + 1)
	lines.push([...types].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0])).map(([type, n]) => `${type} ${n}`).join(" · "))
	if (filters.length) lines.push(`Shown: ${filters.join("; ")}`)
	let y = 86
	lines.forEach((line, i) => {
		doc.setFontSize(i ? 9 : 10.5).setTextColor(...(i ? MUTED : INK))
		const text = doc.splitTextToSize(plain(line), W - 2 * M)
		doc.text(text, M, y)
		y += text.length * 12 + 2
	})

	const heading = (text: string) => {
		doc.setFont("helvetica", "bold").setFontSize(12).setTextColor(...INK)
		doc.text(text, M, y + 14)
		y += 21
	}
	const look = {
		rowPageBreak: "avoid" as const,
		headStyles: { fillColor: HEAD, textColor: INK, fontStyle: "bold" as const },
		alternateRowStyles: { fillColor: [251, 251, 251] as RGB },
		margin: { left: M, right: M, top: M, bottom: 34 },
	}

	const wrong = nodes.filter((n) => n.status === "down" || n.error)
	if (wrong.length) {
		heading("Needs attention")
		autoTable(doc, {
			...look,
			startY: y,
			head: [["Name", "Address", "Status", "Location", "Last polled", "What is wrong"]],
			body: wrong.map((n) => [n.name || n.host, n.host, statuses[n.status] ?? "Unknown", placeOf(n), n.polled ? new Date(n.polled).toLocaleString() : "Never", n.error || "It doesn't answer"].map(plain)),
			styles: { fontSize: 8, cellPadding: 3, textColor: INK, valign: "top" },
			columnStyles: { 0: { fontStyle: "bold" }, 5: { cellWidth: 230 } },
			didParseCell: (d) => {
				if (d.section === "body" && d.column.index === 2) d.cell.styles.textColor = wrong[d.row.index].status === "down" ? RED : AMBER
			},
		})
		y = lastY() + 8
		if (y > H - 120) {
			doc.addPage()
			y = M
		}
		heading("All devices")
	}

	const ids = columns.filter((id) => COLUMNS[id])
	if (!ids.includes("place")) ids.splice(ids.includes("kind") ? ids.indexOf("kind") + 1 : 1, 0, "place")
	const small = ids.length > 11
	const second = small ? 5.8 : 6.6
	autoTable(doc, {
		...look,
		startY: y + 2,
		head: [ids.map((id) => COLUMNS[id].head)],
		body: nodes.map((n) => ids.map((id) => plain(COLUMNS[id].text(n)))),
		styles: { fontSize: small ? 6.8 : 7.6, cellPadding: small ? 2.6 : 3.2, textColor: INK, valign: "middle", overflow: "linebreak" },
		columnStyles: Object.fromEntries(ids.map((id, i) => [i, { halign: COLUMNS[id].right ? ("right" as const) : ("left" as const) }])),
		didParseCell: (d) => {
			const id = ids[d.column.index]
			if (d.section === "head") {
				d.cell.styles.halign = COLUMNS[id].right ? "right" : "left"
				return
			}
			if (id === "status") {
				const n = nodes[d.row.index]
				d.cell.styles.textColor = n.status === "down" ? RED : n.status === "up" && !n.error ? GREEN : AMBER
				d.cell.styles.fontStyle = "bold"
			}
			if (d.cell.raw === "-" || d.cell.raw === "Not defined") d.cell.styles.textColor = MUTED
		},
		// the first line of a name and a device in bold, the second one small
		willDrawCell: (d) => {
			const id = ids[d.column.index]
			if (d.section === "body" && (id === "name" || id === "kind")) d.cell.text = []
		},
		didDrawCell: (d) => {
			const id = ids[d.column.index]
			if (d.section !== "body" || (id !== "name" && id !== "kind")) return
			const n = nodes[d.row.index]
			const [first, ...rest] = plain(COLUMNS[id].text(n)).split("\n")
			const room = d.cell.width - d.cell.padding("horizontal")
			const x = d.cell.x + d.cell.padding("left")
			const size = d.cell.styles.fontSize
			doc.setFont("helvetica", id === "name" ? "bold" : "normal").setFontSize(size).setTextColor(...INK)
			const top = doc.splitTextToSize(first, room) as string[]
			doc.setFont("helvetica", "normal").setFontSize(second)
			const under = rest.length ? (doc.splitTextToSize(rest.join(" "), room) as string[]) : []
			const step = size * 1.15
			let at = d.cell.y + (d.cell.height - top.length * step - under.length * second * 1.15) / 2 + size * 0.85
			doc.setFont("helvetica", id === "name" ? "bold" : "normal").setFontSize(size)
			for (const t of top) {
				doc.text(t, x, at)
				at += step
			}
			doc.setFont("helvetica", "normal").setFontSize(second).setTextColor(...MUTED)
			for (const t of under) {
				doc.text(t, x, at - (size - second) * 0.5)
				at += second * 1.15
			}
			if (id === "name") doc.link(d.cell.x, d.cell.y, d.cell.width, d.cell.height, { url: `http://${n.host.includes(":") ? `[${n.host}]` : n.host}` })
		},
	})

	const pages = doc.getNumberOfPages()
	for (let p = 1; p <= pages; p++) {
		doc.setPage(p).setFont("helvetica", "normal").setFontSize(8).setTextColor(...MUTED)
		doc.text(`Page ${p} of ${pages}`, W - M, H - 16, { align: "right" })
		doc.text("Songololo SNMP nodes", M, H - 16)
	}
	doc.save(`songololo-snmp-nodes-${new Date().toISOString().slice(0, 10)}.pdf`)
}
