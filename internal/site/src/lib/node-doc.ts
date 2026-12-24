import jsPDF from "jspdf"
import autoTable from "jspdf-autotable"
import { pb } from "@/lib/api"
import { deviceTypeLabels, snmpDeviceType, snmpKind } from "@/lib/snmp"
import type { NetworkNodeRecord, SnmpInterface, SnmpNodeRecord } from "@/types"

// Node documentation PDF (fork addition): a one-click datasheet for an SNMP node —
// identity, a guessed physical-port diagram, the nodes/IPs/MACs on each port, uplinks,
// neighbours and type-specific detail (wireless, printer supplies, …).

const C = {
	ink: [23, 23, 23] as [number, number, number],
	muted: [120, 120, 120] as [number, number, number],
	line: [210, 210, 210] as [number, number, number],
	up: [21, 115, 60] as [number, number, number],
	upFill: [134, 216, 160] as [number, number, number],
	down: [150, 150, 150] as [number, number, number],
	downFill: [235, 235, 235] as [number, number, number],
	uplink: [30, 64, 175] as [number, number, number],
	uplinkFill: [147, 185, 250] as [number, number, number],
	red: [220, 38, 38] as [number, number, number],
}

interface NodeScan {
	mac: string
	ip: string
	vulns: number
	max_cvss: number
	open_ports: number
}

function speedLabel(bps?: number) {
	if (!bps) return ""
	const mbps = bps / 1e6
	if (mbps >= 1000) return `${mbps / 1000}G`
	if (mbps >= 1) return `${Math.round(mbps)}M`
	return `${Math.round(bps / 1e3)}K`
}
function duplexLabel(d?: number) {
	return d === 3 ? "FD" : d === 2 ? "HD" : ""
}
function dur(sec: number) {
	if (!sec) return "—"
	const d = Math.floor(sec / 86400)
	const h = Math.floor((sec % 86400) / 3600)
	const m = Math.floor((sec % 3600) / 60)
	if (d > 0) return `${d}d ${h}h`
	if (h > 0) return `${h}h ${m}m`
	return `${m}m`
}

/** physical (ethernet) ports, ordered by index */
function physicalPorts(node: SnmpNodeRecord): SnmpInterface[] {
	const ifs = (node.interfaces ?? []).filter((i) => {
		if (i.t === 6) return true // ethernetCsmacd
		// fall back to a name heuristic when ifType is absent
		if (i.t) return false
		return /^(gi|te|fa|xe|ge|eth|port|^\d+$)/i.test(i.n ?? "")
	})
	return ifs.sort((a, b) => a.i - b.i)
}

/** rasterise a vendor icon (svg or png) to a PNG data URL for embedding; null on failure */
async function rasterize(file: string): Promise<string | null> {
	return new Promise((resolve) => {
		const img = new Image()
		img.crossOrigin = "anonymous"
		img.onload = () => {
			try {
				const cv = document.createElement("canvas")
				cv.width = 32
				cv.height = 32
				const ctx = cv.getContext("2d")
				if (!ctx) return resolve(null)
				ctx.fillStyle = "#fff"
				ctx.fillRect(0, 0, 32, 32)
				ctx.drawImage(img, 0, 0, 32, 32)
				resolve(cv.toDataURL("image/png"))
			} catch {
				resolve(null)
			}
		}
		img.onerror = () => resolve(null)
		img.src = pb.buildURL(`/api/beszel/vendor-icon/${file}`)
	})
}

/** Generate and download the documentation PDF for one SNMP node. */
export async function generateNodeDoc(node: SnmpNodeRecord, agentName: string) {
	// the table row may be a light record without interfaces/metrics — fetch the full one
	node = await pb
		.collection<SnmpNodeRecord>("snmp_nodes")
		.getOne(node.id, { requestKey: `doc-node-${node.id}` })
		.catch(() => node)

	// gather data in parallel
	const [connected, scans, iconMap] = await Promise.all([
		pb
			.collection<NetworkNodeRecord>("network_nodes")
			// network_nodes.device is the device id (snmp_nodes.device), not the record id
			.getFullList({ filter: pb.filter("device={:d}", { d: node.device || node.id }), requestKey: `doc-nn-${node.id}` })
			.catch(() => [] as NetworkNodeRecord[]),
		pb
			.collection<NodeScan>("node_scans")
			.getFullList({ filter: pb.filter("ip={:ip}", { ip: node.host }), requestKey: `doc-scan-${node.id}` })
			.catch(() => [] as NodeScan[]),
		pb
			.send<{ icons: Record<string, string> }>("/api/beszel/vendor-icons", {})
			.then((r) => r.icons ?? {})
			.catch(() => ({}) as Record<string, string>),
	])

	// rasterise the vendor icons we'll need, once
	const vendorFile = (n: { vendor: string; icon: string }) => {
		const slug = n.vendor.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "")
		return iconMap[slug] ?? (n.icon ? (iconMap[n.icon.toLowerCase()] ?? `${n.icon}.png`) : "")
	}
	const files = [...new Set(connected.map(vendorFile).filter(Boolean))]
	const rasterCache = new Map<string, string>()
	await Promise.all(
		files.map(async (f) => {
			const d = await rasterize(f)
			if (d) rasterCache.set(f, d)
		})
	)

	const doc = new jsPDF({ unit: "pt", format: "a4" })
	const W = doc.internal.pageSize.getWidth()
	const M = 40
	let y = M

	const type = snmpDeviceType(node)
	const typeLabel = type ? (deviceTypeLabels[type]?.() ?? "") : ""
	const kind = snmpKind(node)

	// ---- header
	doc.setFont("helvetica", "bold").setFontSize(18).setTextColor(...C.ink)
	doc.text(node.name || node.host, M, y)
	y += 18
	doc.setFont("helvetica", "normal").setFontSize(10).setTextColor(...C.muted)
	doc.text([node.host, [typeLabel, kind, node.model].filter(Boolean).join(" · ")].filter(Boolean).join("   ·   "), M, y)
	y += 8
	doc.setDrawColor(...C.line).line(M, y, W - M, y)
	y += 16

	// ---- identity table
	const vuln = scans.reduce((a, s) => a + (s.vulns || 0), 0)
	const maxCvss = scans.reduce((a, s) => Math.max(a, s.max_cvss || 0), 0)
	const details: [string, string][] = [
		["Location", node.location || "—"],
		["Contact", node.contact || "—"],
		["Vendor", node.vendor || "—"],
		["Model", node.model || "—"],
		["Serial", node.serial || "Unknown"],
		["Firmware", node.firmware || "Unknown"],
		["Base MAC", node.base_mac || "—"],
		["sysDescr", node.sysDescr || "—"],
		["sysName", node.sysName || "—"],
		["sysObjectID", node.sysObjectId || "—"],
		["Uptime", dur(node.uptime)],
		["Status", node.status],
		["Ports up", `${node.ifUp} / ${node.ifTotal}`],
		["Polled by", agentName || "—"],
		["Vulnerabilities", vuln > 0 ? `${vuln} (max CVSS ${maxCvss.toFixed(1)})` : "none found"],
	]
	autoTable(doc, {
		startY: y,
		theme: "plain",
		styles: { fontSize: 9, cellPadding: { top: 2, bottom: 2, left: 0, right: 8 }, textColor: C.ink },
		columnStyles: { 0: { cellWidth: 120, textColor: C.muted }, 1: { cellWidth: (W - 2 * M) / 2 - 120 } },
		body: details.map((d) => [d[0], d[1]]),
		tableWidth: (W - 2 * M) / 2 - 10,
		margin: { left: M },
	})
	// vulnerability flag in red if any
	if (vuln > 0) {
		// biome-ignore lint/suspicious/noExplicitAny: autotable attaches lastAutoTable
		const ly = (doc as any).lastAutoTable.finalY
		doc.setTextColor(...C.red).setFontSize(9).setFont("helvetica", "bold")
		doc.text(`${vuln} known vulnerabilities`, W / 2 + 10, y + 10)
		doc.setFont("helvetica", "normal")
		y = Math.max(ly, y)
	}
	// biome-ignore lint/suspicious/noExplicitAny: autotable attaches lastAutoTable
	y = (doc as any).lastAutoTable.finalY + 20

	// ---- port diagram
	const ports = physicalPorts(node)
	if (ports.length > 0) {
		doc.setFont("helvetica", "bold").setFontSize(11).setTextColor(...C.ink)
		doc.text(`Ports (${ports.length})`, M, y)
		y += 12
		const rows = ports.length > 26 ? 2 : 1
		const perRow = Math.ceil(ports.length / rows)
		const gap = 4
		const pw = Math.min(28, (W - 2 * M - (perRow - 1) * gap) / perRow)
		const ph = 27
		// interleave odd/even into top/bottom rows (as real switches are laid out)
		const ordered = rows === 2 ? [...ports.filter((_, i) => i % 2 === 0), ...ports.filter((_, i) => i % 2 === 1)] : ports
		ordered.forEach((p, idx) => {
			const r = Math.floor(idx / perRow)
			const c = idx % perRow
			const px = M + c * (pw + gap)
			const py = y + r * (ph + gap)
			const isUpl = connected.some((n) => (n.uplink || n.infra) && portMatch(n, p))
			const up = p.o === 1
			const fill = isUpl ? C.uplinkFill : up ? C.upFill : C.downFill
			const stroke = isUpl ? C.uplink : up ? C.up : C.down
			doc.setFillColor(...fill).setDrawColor(...stroke).setLineWidth(0.8)
			doc.roundedRect(px, py, pw, ph, 2, 2, "FD")
			doc.setFontSize(7).setTextColor(...C.ink).setFont("helvetica", "bold")
			doc.text(String(portNum(p)), px + pw / 2, py + 9, { align: "center" })
			if (up && p.s) {
				// speed and duplex on their own lines so the narrow cell doesn't squish them
				doc.setFontSize(5).setFont("helvetica", "bold").setTextColor(12, 60, 32) // dark green, readable on the fill
				doc.text(speedLabel(p.s), px + pw / 2, py + 17, { align: "center" })
				const dx = duplexLabel(p.d)
				if (dx) doc.text(dx, px + pw / 2, py + 23, { align: "center" })
			}
		})
		y += rows * (ph + gap) + 10
		// legend
		doc.setFontSize(7).setFont("helvetica", "normal")
		const legend: [string, [number, number, number]][] = [
			["active", C.up],
			["uplink", C.uplink],
			["down", C.down],
		]
		let lx = M
		for (const [lbl, col] of legend) {
			doc.setFillColor(...col).roundedRect(lx, y - 6, 8, 8, 1, 1, "F")
			doc.setTextColor(...C.muted).text(lbl, lx + 11, y)
			lx += doc.getTextWidth(lbl) + 26
		}
		doc.setTextColor(...C.muted).text("FD full duplex · HD half duplex", lx, y)
		y += 18

		// active-port detail: speed, duplex, live traffic and error counters per port
		const active = ports.filter((p) => p.o === 1)
		if (active.length > 0) {
			// bytes/sec → human bits/sec (network convention)
			const rate = (bps?: number) => {
				if (!bps) return "0"
				const b = bps * 8
				if (b >= 1e9) return (b / 1e9).toFixed(1) + "G"
				if (b >= 1e6) return (b / 1e6).toFixed(1) + "M"
				if (b >= 1e3) return (b / 1e3).toFixed(0) + "K"
				return String(Math.round(b))
			}
			autoTable(doc, {
				startY: y,
				head: [["Port", "Interface", "Speed", "Duplex", "Traffic in/out", "Errors in/out", "MAC"]],
				body: active.map((p) => [
					String(portNum(p)),
					p.n ?? "",
					p.s ? speedLabel(p.s) + "bps" : "—",
					duplexLabel(p.d) || "—",
					`${rate(p.ib)} / ${rate(p.ob)}`,
					`${p.ie || 0} / ${p.oe || 0}`,
					p.m ?? "",
				]),
				styles: { fontSize: 8, cellPadding: 2.5, textColor: C.ink },
				headStyles: { fillColor: [245, 245, 245], textColor: C.ink, fontStyle: "bold" },
				columnStyles: {
					0: { cellWidth: 30 },
					2: { cellWidth: 52 },
					3: { cellWidth: 44 },
					4: { cellWidth: 74 },
					5: { cellWidth: 60 },
				},
				didParseCell: (d) => {
					// flag ports with errors since the last poll in red
					if (d.section === "body" && d.column.index === 5 && d.cell.raw !== "0 / 0") {
						d.cell.styles.textColor = C.red
						d.cell.styles.fontStyle = "bold"
					}
				},
				margin: { left: M, right: M },
			})
			// biome-ignore lint/suspicious/noExplicitAny: lastAutoTable
			y = (doc as any).lastAutoTable.finalY + 18
		}
	}

	// ---- per-port node/ip/mac table
	const byPort = new Map<string, NetworkNodeRecord[]>()
	for (const n of connected) {
		const arr = byPort.get(n.port) ?? []
		arr.push(n)
		byPort.set(n.port, arr)
	}
	const portRows: (string | { content: string })[][] = []
	const iconCells: { row: number; file: string }[] = []
	// nodes with no IP address go in their own table at the bottom
	const noIpRows: string[][] = []
	const noIpIcons: { row: number; file: string }[] = []
	const sortedPorts = [...byPort.keys()].sort((a, b) => (parseInt(a.replace(/\D/g, "")) || 0) - (parseInt(b.replace(/\D/g, "")) || 0))
	for (const port of sortedPorts) {
		const entries = byPort.get(port) ?? []
		// nodes with no IP always go to the bottom table, whatever kind of port they're on
		for (const e of entries.filter((e) => !e.ip)) {
			const r = noIpRows.length
			noIpRows.push([port, e.vendor || "", e.mac, e.device_name || ""])
			const f = vendorFile(e)
			if (f && rasterCache.has(f)) noIpIcons.push({ row: r, file: f })
		}
		const withIp = entries.filter((e) => e.ip)
		// a port is an uplink if it has the uplink flag, faces a recognised neighbour
		// (an LLDP/CDP / polled device → infra), or sees a lot of MACs
		const uplink = entries.some((e) => e.uplink || e.infra) || entries.length > 8
		if (uplink) {
			// don't list every addressed MAC on an uplink — summarise, and name the neighbour
			const macs = entries.reduce((a, e) => a + Math.max(1, e.port_macs || 0), 0)
			const nb = entries.find((e) => e.infra) || entries.find((e) => e.uplink)
			const via = entries.find((e) => e.via)?.via || ""
			const detail = via
				? `${macs} MAC${macs === 1 ? "" : "s"} · via ${via}`
				: nb
					? `to ${nb.vendor || "device"} ${nb.mac}${nb.ip ? ` (${nb.ip})` : ""}`
					: `${macs} MAC${macs === 1 ? "" : "s"}`
			portRows.push([port, "uplink", detail, "", ""])
			continue
		}
		withIp.forEach((e, i) => {
			const r = portRows.length
			portRows.push([i === 0 ? port : "", e.vendor || "", e.mac, e.ip, e.device_name || ""])
			const f = vendorFile(e)
			if (f && rasterCache.has(f)) iconCells.push({ row: r, file: f })
		})
	}
	if (portRows.length > 0) {
		doc.setFont("helvetica", "bold").setFontSize(11).setTextColor(...C.ink)
		doc.text("Connected nodes by port", M, y)
		y += 6
		autoTable(doc, {
			startY: y,
			head: [["Port", "Vendor", "MAC", "IP", "Seen as"]],
			body: portRows,
			styles: { fontSize: 8, cellPadding: 3, textColor: C.ink },
			headStyles: { fillColor: [245, 245, 245], textColor: C.ink, fontStyle: "bold" },
			columnStyles: { 0: { cellWidth: 44 }, 1: { cellWidth: 90 }, 2: { cellWidth: 100 }, 3: { cellWidth: 90 } },
			margin: { left: M, right: M },
			didParseCell: (data) => {
				if (data.section === "body" && data.column.index === 1) data.cell.styles.cellPadding = { top: 3, bottom: 3, left: 16, right: 3 }
			},
			didDrawCell: (data) => {
				if (data.section !== "body" || data.column.index !== 1) return
				const ic = iconCells.find((x) => x.row === data.row.index)
				if (ic) {
					try {
						doc.addImage(rasterCache.get(ic.file) as string, "PNG", data.cell.x + 2, data.cell.y + (data.cell.height - 10) / 2, 10, 10)
					} catch {}
				}
			},
		})
		// biome-ignore lint/suspicious/noExplicitAny: lastAutoTable
		y = (doc as any).lastAutoTable.finalY + 18
	}

	// ---- neighbours (other polled gear / LLDP-CDP)
	const neighbours = connected.filter((n) => n.infra)
	if (neighbours.length > 0) {
		y = ensureSpace(doc, y, 60, M)
		doc.setFont("helvetica", "bold").setFontSize(11).setTextColor(...C.ink)
		doc.text("Neighbours", M, y)
		y += 6
		autoTable(doc, {
			startY: y,
			head: [["Device", "Vendor", "MAC", "Port"]],
			body: neighbours.map((n) => [n.device_name || n.via || "—", n.vendor || "", n.mac, n.port]),
			styles: { fontSize: 8, cellPadding: 3, textColor: C.ink },
			headStyles: { fillColor: [245, 245, 245], textColor: C.ink, fontStyle: "bold" },
			margin: { left: M, right: M },
		})
		// biome-ignore lint/suspicious/noExplicitAny: lastAutoTable
		y = (doc as any).lastAutoTable.finalY + 18
	}

	// ---- type-specific
	const metricRows = typeSpecific(node, type)
	if (metricRows.length > 0) {
		y = ensureSpace(doc, y, 60, M)
		doc.setFont("helvetica", "bold").setFontSize(11).setTextColor(...C.ink)
		const heading = type === "ap" ? "Wireless" : type === "printer" ? "Supplies" : "Readings"
		doc.text(heading, M, y)
		y += 6
		autoTable(doc, {
			startY: y,
			body: metricRows,
			theme: "striped",
			styles: { fontSize: 9, cellPadding: 3, textColor: C.ink },
			columnStyles: { 0: { textColor: C.muted, cellWidth: 200 } },
			margin: { left: M, right: M },
		})
	}

	// ---- nodes with no IP address (their own table at the bottom)
	if (noIpRows.length > 0) {
		y = ensureSpace(doc, y, 80, M)
		doc.setFont("helvetica", "bold").setFontSize(11).setTextColor(...C.ink)
		doc.text(`Nodes without an IP address (${noIpRows.length})`, M, y)
		y += 6
		autoTable(doc, {
			startY: y,
			head: [["Port", "Vendor", "MAC", "Seen as"]],
			body: noIpRows,
			styles: { fontSize: 8, cellPadding: 3, textColor: C.ink },
			headStyles: { fillColor: [245, 245, 245], textColor: C.ink, fontStyle: "bold" },
			columnStyles: { 0: { cellWidth: 44 }, 1: { cellWidth: 110 }, 2: { cellWidth: 110 } },
			margin: { left: M, right: M },
			didParseCell: (data) => {
				if (data.section === "body" && data.column.index === 1) data.cell.styles.cellPadding = { top: 3, bottom: 3, left: 16, right: 3 }
			},
			didDrawCell: (data) => {
				if (data.section !== "body" || data.column.index !== 1) return
				const ic = noIpIcons.find((x) => x.row === data.row.index)
				if (ic) {
					try {
						doc.addImage(rasterCache.get(ic.file) as string, "PNG", data.cell.x + 2, data.cell.y + (data.cell.height - 10) / 2, 10, 10)
					} catch {}
				}
			},
		})
	}

	// footer on every page
	const pages = doc.getNumberOfPages()
	for (let p = 1; p <= pages; p++) {
		doc.setPage(p)
		doc.setFontSize(7).setTextColor(...C.muted).setFont("helvetica", "normal")
		doc.text(`Songololo · generated ${new Date().toLocaleString()}`, M, doc.internal.pageSize.getHeight() - 20)
		doc.text(`${p} / ${pages}`, W - M, doc.internal.pageSize.getHeight() - 20, { align: "right" })
	}

	doc.save(`${(node.name || node.host).replace(/[^\w.-]+/g, "_")}.pdf`)
}

function portNum(p: SnmpInterface): number | string {
	const m = (p.n ?? "").match(/(\d+)(?!.*\d)/)
	return m ? Number(m[1]) : p.i
}
function portMatch(n: NetworkNodeRecord, p: SnmpInterface): boolean {
	if (n.if_index && n.if_index === p.i) return true
	return String(portNum(p)) === (n.port ?? "").replace(/\D/g, "")
}
function ensureSpace(doc: jsPDF, y: number, needed: number, margin: number): number {
	if (y + needed > doc.internal.pageSize.getHeight() - 40) {
		doc.addPage()
		return margin
	}
	return y
}

/** type-specific readings: wireless for APs, supplies for printers, else key metrics */
function typeSpecific(node: SnmpNodeRecord, type: string): string[][] {
	const cats = type === "ap" ? ["wireless"] : type === "printer" ? ["printer", "supplies", "paper"] : ["cooling", "power", "health", "wireless", "printer", "supplies"]
	const rows: string[][] = []
	for (const m of node.metrics ?? []) {
		if (!cats.includes(m.c)) continue
		const val = m.v !== undefined ? `${m.v}${m.u ? ` ${m.u}` : ""}` : (m.t ?? "")
		if (val) rows.push([m.l, m.s ? `${val}  (${m.s})` : val])
	}
	return rows
}
