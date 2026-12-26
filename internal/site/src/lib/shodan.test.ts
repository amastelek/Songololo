import { expect, test } from "bun:test"
import { portNames, softwareFor, softwareOf } from "./shodan"

test("ports", () => {
	expect(portNames([443, 3389, 23, 12345, 22])).toEqual({ normal: ["22 SSH", "443 HTTPS", "12345"], risky: ["23 Telnet", "3389 Remote Desktop"] })
})
test("software", () => {
	const s = softwareOf(["cpe:/a:openbsd:openssh:7.4", "cpe:2.3:a:apache:http_server:2.4.49:*:*:*:*:*:*:*", "cpe:/a:f5:nginx", "cpe:/a:f5:nginx:1.18", "cpe:/o:linux:linux_kernel", "cpe:/a:x:100%", "junk"])
	expect(s.map((x) => x.text)).toEqual(["openssh 7.4", "http server 2.4.49", "nginx 1.18", "linux kernel", "100%"])
	expect(softwareFor("A flaw in Apache HTTP Server 2.4.49", s)).toBe("http server 2.4.49")
	expect(softwareFor("Something else", s)).toBeUndefined()
})
