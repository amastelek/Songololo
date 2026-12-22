/**
 * A small terminal emulator for fastfetch's output (fork addition): it handles the
 * colours (SGR: 16, 256 and true colour, bold, dim, italic, underline, inverse) and the
 * cursor moves fastfetch uses to print its details beside the logo (up, down, forward,
 * back, column, erase line). Anything else is ignored.
 */

export interface AnsiStyle {
	fg?: string
	bg?: string
	bold?: boolean
	dim?: boolean
	italic?: boolean
	underline?: boolean
	inverse?: boolean
}

export interface AnsiCell {
	ch: string
	style: AnsiStyle
}

export interface AnsiSpan {
	text: string
	style: AnsiStyle
}

// xterm's default 16 colours
const base16 = [
	"#000000",
	"#cd3131",
	"#0dbc79",
	"#e5e510",
	"#2472c8",
	"#bc3fbc",
	"#11a8cd",
	"#e5e5e5",
	"#666666",
	"#f14c4c",
	"#23d18b",
	"#f5f543",
	"#3b8eea",
	"#d670d6",
	"#29b8db",
	"#ffffff",
]

function color256(n: number): string {
	if (n < 16) return base16[n]
	if (n < 232) {
		const i = n - 16
		const c = [Math.floor(i / 36), Math.floor(i / 6) % 6, i % 6].map((v) => (v ? 55 + v * 40 : 0))
		return `rgb(${c[0]},${c[1]},${c[2]})`
	}
	const g = 8 + (n - 232) * 10
	return `rgb(${g},${g},${g})`
}

function applySgr(params: number[], style: AnsiStyle): AnsiStyle {
	let s = { ...style }
	if (params.length === 0) params = [0]
	for (let i = 0; i < params.length; i++) {
		const p = params[i]
		if (p === 0) s = {}
		else if (p === 1) s.bold = true
		else if (p === 2) s.dim = true
		else if (p === 3) s.italic = true
		else if (p === 4) s.underline = true
		else if (p === 7) s.inverse = true
		else if (p === 22) {
			s.bold = false
			s.dim = false
		} else if (p === 23) s.italic = false
		else if (p === 24) s.underline = false
		else if (p === 27) s.inverse = false
		else if (p >= 30 && p <= 37) s.fg = base16[p - 30]
		else if (p >= 90 && p <= 97) s.fg = base16[p - 90 + 8]
		else if (p === 39) s.fg = undefined
		else if (p >= 40 && p <= 47) s.bg = base16[p - 40]
		else if (p >= 100 && p <= 107) s.bg = base16[p - 100 + 8]
		else if (p === 49) s.bg = undefined
		else if (p === 38 || p === 48) {
			let c: string | undefined
			if (params[i + 1] === 5 && params[i + 2] !== undefined) {
				c = color256(params[i + 2])
				i += 2
			} else if (params[i + 1] === 2 && params[i + 4] !== undefined) {
				c = `rgb(${params[i + 2]},${params[i + 3]},${params[i + 4]})`
				i += 4
			}
			if (p === 38) s.fg = c
			else s.bg = c
		}
	}
	return s
}

const MAX_ROWS = 400
const MAX_COLS = 400

/** renderAnsi lays the text out on a grid and returns its rows as styled spans. */
export function renderAnsi(text: string): AnsiSpan[][] {
	const grid: AnsiCell[][] = []
	let row = 0
	let col = 0
	let style: AnsiStyle = {}
	const put = (ch: string) => {
		if (row >= MAX_ROWS || col >= MAX_COLS) return
		while (grid.length <= row) grid.push([])
		const line = grid[row]
		while (line.length < col) line.push({ ch: " ", style: {} })
		line[col] = { ch, style }
		col++
	}
	const chars = Array.from(text) // whole code points: logos use block and braille characters
	for (let i = 0; i < chars.length; i++) {
		const c = chars[i]
		if (c === "\x1b") {
			const next = chars[i + 1]
			if (next === "[") {
				// CSI: parameters, then a final byte
				let j = i + 2
				let raw = ""
				while (j < chars.length && !/[@-~]/.test(chars[j])) raw += chars[j++]
				const final = chars[j]
				i = j
				const priv = raw.startsWith("?")
				const nums = (priv ? raw.slice(1) : raw).split(";").map((x) => (x === "" ? NaN : Number.parseInt(x, 10)))
				const n = Number.isNaN(nums[0]) ? 1 : nums[0]
				if (priv) continue // ?25l, ?7l and the like
				switch (final) {
					case "m":
						style = applySgr(
							nums.filter((x) => !Number.isNaN(x)),
							style
						)
						break
					case "A":
						row = Math.max(0, row - n)
						break
					case "B":
						row += n
						break
					case "C":
						col = Math.min(MAX_COLS, col + n)
						break
					case "D":
						col = Math.max(0, col - n)
						break
					case "G":
						col = Math.max(0, n - 1)
						break
					case "H":
					case "f":
						row = Math.max(0, n - 1)
						col = Math.max(0, (Number.isNaN(nums[1]) ? 1 : nums[1]) - 1)
						break
					case "K":
						if (grid[row]) grid[row].length = Math.min(grid[row].length, col)
						break
				}
			} else if (next === "]") {
				// OSC (window title and the like): skip to BEL or ESC \
				let j = i + 2
				while (j < chars.length && chars[j] !== "\x07" && !(chars[j] === "\x1b" && chars[j + 1] === "\\")) j++
				i = chars[j] === "\x1b" ? j + 1 : j
			} else {
				i++ // a two-character escape
			}
			continue
		}
		if (c === "\n") {
			row++
			col = 0
		} else if (c === "\r") {
			col = 0
		} else if (c === "\t") {
			col = Math.min(MAX_COLS, (Math.floor(col / 8) + 1) * 8)
		} else if (c >= " " || c > "\x7f") {
			put(c)
		}
	}
	// trailing empty rows go
	while (grid.length && grid[grid.length - 1].every((x) => x.ch === " ")) grid.pop()
	return grid.map((line) => {
		const spans: AnsiSpan[] = []
		for (const cell of line) {
			const last = spans[spans.length - 1]
			if (last && sameStyle(last.style, cell.style)) last.text += cell.ch
			else spans.push({ text: cell.ch, style: cell.style })
		}
		return spans
	})
}

function sameStyle(a: AnsiStyle, b: AnsiStyle) {
	return (
		a.fg === b.fg &&
		a.bg === b.bg &&
		!!a.bold === !!b.bold &&
		!!a.dim === !!b.dim &&
		!!a.italic === !!b.italic &&
		!!a.underline === !!b.underline &&
		!!a.inverse === !!b.inverse
	)
}

/** plainText is the output without escapes, laid out like the terminal shows it. */
export function plainText(rows: AnsiSpan[][]) {
	return rows.map((r) => r.map((s) => s.text).join("").trimEnd()).join("\n")
}
