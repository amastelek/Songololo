import { expect, test } from "bun:test"
import { mitigation, productName } from "./vuln-mitigation"

test("mitigation", () => {
	expect(productName("OpenSSH 7.4 (protocol 2.0)")).toBe("OpenSSH")
	expect(productName("Apache httpd 2.4.6")).toBe("Apache httpd")
	expect(mitigation({ fixed: ["9.6"] }, "OpenSSH 7.4")).toBe("Update OpenSSH to 9.6 or later. Limit SSH to management addresses.")
	expect(mitigation({ last: ["7.7"] }, "OpenSSH 7.4")).toContain("to a version after 7.7")
	expect(mitigation(undefined, undefined)).toBe(
		"Update the affected software or the device firmware to the latest version. Limit access to this port to the hosts that need it."
	)
	expect(mitigation({ rejected: true }, "x")).toContain("withdrawn")
})
