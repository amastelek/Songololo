import jsPDF from "jspdf"
import autoTable from "jspdf-autotable"
import { flushSync } from "react-dom"
import { createRoot } from "react-dom/client"
import { vendorSlug } from "@/components/nodes/vendor-icon"
import { deviceTypeIcons } from "@/components/snmp-table/device-type"
import { pb } from "@/lib/api"
import { type AreaBlock, type Building, type RackPiece, layOut } from "@/lib/buildings"
import type { DeviceStatus, Rag } from "@/lib/device-status"
import { order } from "@/lib/device-status"
import { deviceTypeLabels } from "@/lib/snmp"
import { plain } from "@/lib/vuln-report"
import type { Wire } from "@/lib/wires"

// The Buildings page as a PDF (fork addition): the same diagram on paper, then every device
// in a table, since there is nothing to hover over on paper.

type RGB = [number, number, number]
const INK: RGB = [23, 23, 23]
const MUTED: RGB = [110, 110, 110]
const LINE: RGB = [200, 200, 200]
const BAND: RGB = [240, 240, 240]
const WHITE: RGB = [255, 255, 255]
const COLOR: Record<Rag, RGB> = { red: [220, 38, 38], amber: [245, 158, 11], green: [22, 163, 74], none: [170, 170, 170] }
const NOT_DEFINED = "Not defined"

type Device = DeviceStatus & { alts: string[]; category: string }
interface Picture {
	data: string
	ratio: number
}

/** a picture as PNG, for the PDF; null when it can't be loaded */
function toPng(src: string, background?: string): Promise<Picture | null> {
	return new Promise((resolve) => {
		const img = new Image()
		img.crossOrigin = "anonymous"
		img.onload = () => {
			try {
				const ratio = (img.naturalWidth || 1) / (img.naturalHeight || 1)
				const canvas = document.createElement("canvas")
				canvas.height = 64
				canvas.width = Math.max(1, Math.round(64 * ratio))
				const ctx = canvas.getContext("2d")
				if (!ctx) return resolve(null)
				if (background) {
					ctx.fillStyle = background
					ctx.fillRect(0, 0, canvas.width, canvas.height)
				}
				ctx.imageSmoothingQuality = "high"
				ctx.drawImage(img, 0, 0, canvas.width, canvas.height)
				resolve({ data: canvas.toDataURL("image/png"), ratio })
			} catch {
				resolve(null)
			}
		}
		img.onerror = () => resolve(null)
		img.src = src
	})
}

/** the category icons, as they are on the page */
async function categoryIcons(types: string[]) {
	const out = new Map<string, Picture>()
	for (const type of types) {
		const Icon = deviceTypeIcons[type]
		if (!Icon) continue
		const box = document.createElement("div")
		const root = createRoot(box)
		flushSync(() => root.render(<Icon size={64} color="#404040" strokeWidth={1.75} />))
		const png = await toPng(`data:image/svg+xml;charset=utf-8,${encodeURIComponent(box.innerHTML)}`)
		root.unmount()
		if (png) out.set(type, png)
	}
	return out
}

/** the logos of the makers, by name */
async function vendorLogos(devices: Device[], files: Record<string, string>) {
	const out = new Map<string, Picture>()
	const codes = new Map(devices.filter((d) => d.vendor).map((d) => [d.vendor, d.icon]))
	await Promise.all(
		[...codes].map(async ([vendor, code]) => {
			const file = files[vendorSlug(vendor)] ?? (code ? (files[code.toLowerCase()] ?? `${code}.png`) : "")
			const png = file && (await toPng(pb.buildURL(`/api/beszel/vendor-icon/${file}`), "#fff"))
			if (png) out.set(vendor, png)
		})
	)
	return out
}

const worst = (devices: Device[]) => order.find((r) => devices.some((d) => d.rag === r)) ?? "none"

/** Creates and downloads the PDF. */
export async function generateBuildingsPdf(buildings: Building<Device>[], unplaced: Device[], logoFiles: Record<string, string>, wires: Wire[]) {
	// with the names as in the diagram: a device can spell its location with other capitals
	const rows: { d: Device; at: string[] }[] = [
		...buildings.flatMap((b) => b.areas.flatMap((a) => a.placements.flatMap((p) => p.devices.map((d) => ({ d, at: [b.name, a.name, p.name] }))))),
		...unplaced.map((d) => ({ d, at: ["", "", ""] })),
	]
	const devices = rows.map((r) => r.d)
	const [icons, logos] = await Promise.all([
		categoryIcons([...new Set(devices.map((d) => d.category))]),
		vendorLogos(devices, logoFiles),
	])

	const doc = new jsPDF({ unit: "pt", format: "a4", orientation: "landscape", compress: true })
	const W = doc.internal.pageSize.getWidth()
	const H = doc.internal.pageSize.getHeight()
	const M = 30
	const END = H - 34
	const PAD = 8 // inside a building, and an area
	const GAP = 8
	const RACK = 176
	const UNIT = 15
	const HEAD = 17 // of a rack and an area
	const COLUMNS = 4
	const UNITS = 24 // a rack this high still fits on a page of its own
	const inner = W - 2 * M - 2 * PAD
	const areaWidth = (columns: number) => 2 * PAD + columns * RACK + (columns - 1) * GAP
	const rackHeight = (r: RackPiece<Device>) => HEAD + 6 + Math.max(1, r.devices.length) * UNIT

	const font = (size: number, bold = false, color = INK) =>
		doc.setFont("helvetica", bold ? "bold" : "normal").setFontSize(size).setTextColor(...color)
	/** the text, cut off to fit */
	const fit = (text: string, width: number) => {
		const s = plain(text)
		if (doc.getTextWidth(s) <= width) return s
		let n = s.length
		while (n > 1 && doc.getTextWidth(`${s.slice(0, n)}...`) > width) n--
		return `${s.slice(0, n).trimEnd()}...`
	}
	/** counts per colour, ending at x; returns where they begin */
	const counts = (list: Device[], x: number, y: number, size: number) => {
		font(size, true, MUTED)
		for (const rag of [...order].reverse()) {
			const n = list.filter((d) => d.rag === rag).length
			if (!n) continue
			x -= doc.getTextWidth(String(n))
			doc.text(String(n), x, y)
			x -= size * 0.95
			doc.setFillColor(...COLOR[rag]).roundedRect(x, y - size * 0.72, size * 0.72, size * 0.72, 1, 1, "F")
			x -= 7
		}
		return x
	}
	const unit = (d: Device, x: number, y: number, width: number) => {
		doc.setDrawColor(...LINE).setLineWidth(0.5).setFillColor(...WHITE).roundedRect(x, y, width, UNIT - 2, 1.5, 1.5, "FD")
		const mid = y + (UNIT - 2) / 2
		doc.setFillColor(...COLOR[d.rag]).roundedRect(x + 4, mid - 3, 6, 6, 1, 1, "F")
		let at = x + 14
		const icon = icons.get(d.category)
		if (icon) doc.addImage(icon.data, "PNG", at, mid - 4.5, 9, 9, `type-${d.category}`, "FAST")
		at += 12
		const logo = logos.get(d.vendor)
		if (logo) {
			const w = Math.min(34, 9 * logo.ratio)
			const h = w / logo.ratio
			doc.addImage(logo.data, "PNG", at, mid - h / 2, w, h, `vendor-${d.vendor}`, "FAST")
			at += w + 3
		}
		font(7)
		doc.text(fit(d.name, x + width - at - 3), at, mid + 2.5)
	}
	const rack = (r: RackPiece<Device>, x: number, y: number) => {
		const h = rackHeight(r)
		const rag = worst(r.devices)
		doc.setFillColor(248, 248, 248).roundedRect(x, y, RACK, h, 3, 3, "F")
		doc.setFillColor(...BAND).roundedRect(x, y, RACK, HEAD, 3, 3, "F")
		const left = counts(r.devices, x + RACK - 5, y + 11.5, 7)
		font(8, !!r.name, r.name ? INK : MUTED)
		doc.text(fit(`${r.name || NOT_DEFINED}${r.part ? " (continued)" : ""}`, left - x - 6), x + 6, y + 11.5)
		// the holes in the rails
		doc.setFillColor(175, 175, 175)
		for (let hole = y + HEAD + 6; hole < y + h - 2; hole += 6) {
			doc.circle(x + 5, hole, 0.7, "F")
			doc.circle(x + RACK - 5, hole, 0.7, "F")
		}
		r.devices.forEach((d, i) => unit(d, x + 10, y + HEAD + 4 + i * UNIT, RACK - 20))
		if (!r.devices.length) {
			font(7, false, MUTED)
			doc.text("Empty", x + RACK / 2, y + HEAD + 13, { align: "center" })
		}
		doc.setDrawColor(...(rag === "red" || rag === "amber" ? COLOR[rag] : ([150, 150, 150] as RGB))).setLineWidth(1)
		if (!r.name) doc.setLineDashPattern([3, 2], 0)
		doc.roundedRect(x, y, RACK, h, 3, 3, "S")
		doc.setLineDashPattern([], 0)
	}

	// ---- title
	font(20, true)
	doc.text("Buildings", M, 46)
	font(10, false, MUTED)
	const plural = (n: number, one: string, more = `${one}s`) => `${n} ${n === 1 ? one : more}`
	const areas = buildings.flatMap((b) => b.areas.filter((a) => a.name))
	doc.text(
		plain(
			`Songololo \u00b7 ${new Date().toLocaleString()} \u00b7 ${plural(buildings.length, "building")}, ${plural(areas.length, "area")}, ${plural(
				buildings.flatMap((b) => b.areas.flatMap((a) => a.placements.filter((p) => p.name))).length,
				"placement"
			)}, ${plural(devices.length, "SNMP device")}`
		),
		M,
		61
	)
	// what the colours mean
	font(8, false, MUTED)
	let lx = W - M
	for (const [rag, text] of [["none", "no data"], ["green", "fine"], ["amber", "needs attention"], ["red", "down"]] as [Rag, string][]) {
		if (rag === "none" && !devices.some((d) => d.rag === "none")) continue
		lx -= doc.getTextWidth(text)
		doc.text(text, lx, 61)
		lx -= 9
		doc.setFillColor(...COLOR[rag]).roundedRect(lx, 55, 6, 6, 1, 1, "F")
		lx -= 10
	}
	let y = 76

	// ---- the diagram
	for (const b of buildings) {
		const all = b.areas.flatMap((a) => a.placements.flatMap((p) => p.devices))
		let top = 0
		const open = (more: boolean) => {
			// the roof
			doc.setFillColor(...BAND).setDrawColor(...LINE).setLineWidth(0.75).rect(M + 14, y, W - 2 * M - 28, 5, "FD")
			y += 5
			top = y
			doc.setFillColor(...BAND).rect(M, y, W - 2 * M, 24, "F")
			const left = counts(all, W - M - PAD, y + 16, 9)
			font(13, true)
			doc.text(fit(`${b.name}${more ? " (continued)" : ""}`, left - M - 2 * PAD), M + PAD, y + 16.5)
			y += 24 + PAD
		}
		const close = () => {
			doc.setDrawColor(150, 150, 150).setLineWidth(1).rect(M, top, W - 2 * M, y - top, "S")
		}
		const nextPage = () => {
			close()
			doc.addPage()
			y = M
			open(true)
		}
		const lines = layOut(b.areas, COLUMNS, UNITS, areaWidth, inner, GAP)
		const rowsOf = (a: AreaBlock<Device>) => {
			const rows: RackPiece<Device>[][] = []
			for (let i = 0; i < a.racks.length; i += COLUMNS) rows.push(a.racks.slice(i, i + COLUMNS))
			return rows.length ? rows : [[]]
		}
		const high = (row: RackPiece<Device>[]) => Math.max(14, ...row.map(rackHeight))
		const firstLine = lines.length ? HEAD + PAD + Math.max(...lines[0].map((a) => high(rowsOf(a)[0]))) : 14
		// a building begins where at least its first line of areas fits
		if (y + 29 + 2 * PAD + firstLine > END && y > 80) {
			doc.addPage()
			y = M
		}
		open(false)
		if (!lines.length) {
			font(8, false, MUTED)
			doc.text("No areas yet", M + PAD, y + 8)
			y += 14 + PAD
		}
		for (const line of lines) {
			const rows = line.map(rowsOf)
			const spare = inner - line.reduce((sum, a) => sum + areaWidth(a.columns), 0) - GAP * (line.length - 1)
			let drawn = 0
			const count = Math.max(...rows.map((r) => r.length))
			let more = false
			while (drawn < count) {
				if (y + HEAD + PAD + Math.max(...rows.map((r) => high(r[drawn] ?? []))) > END - PAD) nextPage()
				// as many rows as fit on this page
				const begin = y
				let bottom = y + HEAD
				let n = drawn
				while (n < count) {
					const h = Math.max(...rows.map((r) => high(r[n] ?? [])))
					if (n > drawn && bottom + h + PAD > END - PAD) break
					bottom += h + PAD
					n++
				}
				let x = M + PAD
				line.forEach((a, i) => {
					const w = areaWidth(a.columns) + spare / line.length
					const inside = a.racks.flatMap((r) => r.devices)
					doc.setDrawColor(...LINE).setLineWidth(0.75).roundedRect(x, begin, w, bottom - begin, 3, 3, "S")
					const left = counts(inside, x + w - PAD, begin + 12, 8)
					font(9, !!a.name, a.name ? INK : MUTED)
					doc.text(fit(`${a.name || NOT_DEFINED}${more ? " (continued)" : ""}`, left - x - PAD - 4), x + PAD, begin + 12)
					let ry = begin + HEAD
					for (const row of rows[i].slice(drawn, n)) {
						row.forEach((r, k) => rack(r, x + PAD + k * (RACK + GAP), ry))
						if (!row.length) {
							font(7, false, MUTED)
							doc.text("No placements yet", x + PAD, ry + 7)
						}
						ry += high(row) + PAD
					}
					x += w + GAP
				})
				y = bottom + PAD
				drawn = n
				more = true
			}
		}
		close()
		y += 16
	}

	// ---- devices without a place
	if (unplaced.length) {
		const width = (W - 2 * M - 2 * PAD - 3 * 6) / COLUMNS
		const heading = (more: boolean) => {
			font(11, true)
			doc.text(`${NOT_DEFINED}${more ? " (continued)" : ""}`, M, y + 9)
			const w = doc.getTextWidth(`${NOT_DEFINED}${more ? " (continued)" : ""}`)
			font(8, false, MUTED)
			doc.text("No location in the form Building.Area.Placement", M + w + 8, y + 9)
			y += 17
		}
		if (y + 17 + 2 * PAD + UNIT > END) {
			doc.addPage()
			y = M
		}
		heading(false)
		for (let i = 0; i < unplaced.length; ) {
			const rows = Math.min(Math.ceil((unplaced.length - i) / COLUMNS), Math.max(1, Math.floor((END - y - 2 * PAD) / UNIT)))
			doc.setDrawColor(150, 150, 150).setLineWidth(0.75).setLineDashPattern([3, 2], 0)
			doc.rect(M, y, W - 2 * M, rows * UNIT + 2 * PAD - 2, "S")
			doc.setLineDashPattern([], 0)
			for (const [k, d] of unplaced.slice(i, i + rows * COLUMNS).entries())
				unit(d, M + PAD + (k % COLUMNS) * (width + 6), y + PAD + Math.floor(k / COLUMNS) * UNIT, width)
			i += rows * COLUMNS
			y += rows * UNIT + 2 * PAD + 14
			if (i < unplaced.length) {
				doc.addPage()
				y = M
				heading(true)
			}
		}
	}

	// ---- the devices in a table
	if (devices.length) {
		doc.addPage()
		font(13, true)
		doc.text("Devices", M, 42)
		autoTable(doc, {
			startY: 52,
			margin: { left: M, right: M, top: M, bottom: 34 },
			theme: "grid",
			styles: { fontSize: 7.5, cellPadding: 3, textColor: INK, lineColor: LINE, lineWidth: 0.5, overflow: "linebreak" },
			headStyles: { fillColor: BAND, textColor: INK, fontStyle: "bold" },
			rowPageBreak: "avoid",
			head: [["Building", "Area", "Placement", "Device", "Address", "Category", "Vendor and model", "Serial number", "Status"]],
			body: rows.map(({ d, at }) =>
				[
					...at.map((name) => name || NOT_DEFINED),
					d.name,
					[d.host, ...d.alts].join("\n"),
					deviceTypeLabels[d.category]?.() ?? "Other",
					[d.vendor, d.model].filter(Boolean).join(" ") || "Unknown",
					d.serial || "Unknown",
					d.reasons?.join(". ") || (d.rag === "none" ? "No data" : "Up"),
				].map(plain)
			),
			columnStyles: { 0: { cellWidth: 74 }, 1: { cellWidth: 70 }, 2: { cellWidth: 70 }, 4: { cellWidth: 72 }, 5: { cellWidth: 72 }, 7: { cellWidth: 82 }, 8: { cellWidth: 118 } },
			didParseCell: (c) => {
				if (c.section !== "body") return
				if (c.cell.raw === NOT_DEFINED || c.cell.raw === "Unknown") c.cell.styles.textColor = MUTED
				if (c.column.index === 8) {
					const rag = devices[c.row.index].rag
					c.cell.styles.textColor = rag === "amber" ? [180, 83, 9] : rag === "none" ? MUTED : COLOR[rag]
				}
			},
		})
	}

	// ---- the connections, which would only be a tangle across pages
	if (wires.length) {
		const name = new Map(devices.map((d) => [d.device ?? "", d.name]))
		const from = { lldp: "LLDP", cdp: "CDP", mac: "MAC table" }
		doc.addPage()
		font(13, true)
		doc.text("Connections", M, 42)
		autoTable(doc, {
			startY: 52,
			margin: { left: M, right: M, top: M, bottom: 34 },
			theme: "grid",
			styles: { fontSize: 7.5, cellPadding: 3, textColor: INK, lineColor: LINE, lineWidth: 0.5, overflow: "linebreak" },
			headStyles: { fillColor: BAND, textColor: INK, fontStyle: "bold" },
			rowPageBreak: "avoid",
			head: [["Device", "Port", "Connected to", "Port", "Known from"]],
			body: wires
				.map((w) => [
					name.get(w.a) ?? "",
					w.aPort || "Unknown",
					name.get(w.b) ?? "",
					w.bPort || "Unknown",
					from[w.how] + (w.near ? ", maybe through another device" : ""),
				])
				.sort((a, b) => a[0].localeCompare(b[0], undefined, { numeric: true }) || a[1].localeCompare(b[1], undefined, { numeric: true }))
				.map((row) => row.map(plain)),
			didParseCell: (c) => {
				if (c.section === "body" && c.cell.raw === "Unknown") c.cell.styles.textColor = MUTED
			},
		})
	}

	const pages = doc.getNumberOfPages()
	for (let p = 1; p <= pages; p++) {
		doc.setPage(p)
		font(8, false, MUTED)
		doc.text("Songololo buildings", M, H - 16)
		doc.text(`Page ${p} of ${pages}`, W - M, H - 16, { align: "right" })
	}
	doc.save(`songololo-buildings-${new Date().toISOString().slice(0, 10)}.pdf`)
}
