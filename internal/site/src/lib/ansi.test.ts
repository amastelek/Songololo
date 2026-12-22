import { describe, expect, test } from "bun:test"
import { plainText, renderAnsi } from "./ansi"

const E = "\x1b"
// the way fastfetch prints: logo, cursor back up and far left, then each info line
// moved right past the logo
const sample =
	`${E}[?25l${E}[?7l` +
	`${E}[1m${E}[38;5;27m  /\\  ${E}[0m\n` +
	`${E}[1m${E}[38;5;27m /  \\ ${E}[0m\n` +
	`${E}[1m${E}[38;5;27m/____\\${E}[0m\n` +
	`${E}[3A${E}[9999999D` +
	`${E}[9C${E}[1;38;2;80;160;255mron${E}[0m@${E}[1;38;2;80;160;255mbms${E}[0m\n` +
	`${E}[9C${E}[1;34mOS${E}[0m: openSUSE Leap 15.6 x86_64\n` +
	`${E}[9C${E}[1;34mKernel${E}[0m: Linux 6.4\n` +
	`${E}[9C${E}[30m███${E}[31m███${E}[0m\n` +
	`${E}[?25h${E}[?7h`

describe("renderAnsi", () => {
	test("puts the details beside the logo", () => {
		const rows = renderAnsi(sample)
		expect(plainText(rows)).toBe(
			[
				"  /\\     ron@bms",
				" /  \\    OS: openSUSE Leap 15.6 x86_64",
				"/____\\   Kernel: Linux 6.4",
				"         ██████",
			].join("\n")
		)
	})
	test("keeps colours", () => {
		const rows = renderAnsi(sample)
		const logo = rows[0].find((s) => s.text.includes("/\\"))
		expect(logo?.style.fg).toBe("rgb(0,95,255)")
		expect(logo?.style.bold).toBe(true)
		const user = rows[0].find((s) => s.text === "ron")
		expect(user?.style.fg).toBe("rgb(80,160,255)")
		const key = rows[1].find((s) => s.text === "OS")
		expect(key?.style.fg).toBe("#2472c8")
		expect(rows[3].some((s) => s.text === "███" && s.style.fg === "#cd3131")).toBe(true)
	})
	test("erase to end of line and OSC titles", () => {
		const rows = renderAnsi(`abcdef\r${E}[3C${E}[K!${E}]0;title\x07\n`)
		expect(plainText(rows)).toBe("abc!")
	})
})
