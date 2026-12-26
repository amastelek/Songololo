import { expect, test } from "bun:test"
import { addReport, healthOf, parseTargets, realLoss, shownHops, type TraceHop, type TraceResult, traceGraph, traceRails } from "./nettrace"

const hop = (ttl: number, ip: string, recv = 3, avg = ttl): TraceHop => ({
	ttl,
	hosts: ip ? [{ ip }] : [],
	sent: 3,
	recv: ip ? recv : 0,
	last: avg,
	avg,
	best: avg,
	worst: avg,
	jitter: 0,
})
const report = (ip: string, reached: boolean, ...ips: string[]): TraceResult => ({ target: ip, ip, reached, hops: ips.map((x, i) => hop(i + 1, x)) })

test("targets", () => {
	expect(parseTargets(" 8.8.8.8, 1.1.1.1,8.8.8.8 ,, sw1")).toEqual(["8.8.8.8", "1.1.1.1", "sw1"])
})

test("reports add up", () => {
	let t = addReport(undefined, { target: "x", ip: "9", reached: true, hops: [hop(1, "1", 3, 1), hop(2, "9", 1, 10)] })
	t = addReport(t, { target: "x", ip: "9", reached: true, hops: [hop(1, "2", 3, 3), hop(2, "")] })
	expect(t.hops[0]).toMatchObject({ sent: 6, recv: 6, avg: 2, best: 1, worst: 3, series: [1, 3] })
	expect(t.hops[0].hosts.map((h) => h.ip)).toEqual(["2", "1"])
	expect(t.hops[1]).toMatchObject({ sent: 6, recv: 1, avg: 10, best: 10, last: 10, series: [10, null] })
	expect(addReport(t, report("8", true, "1")).hops[0].sent).toBe(3)
})

test("loss that doesn't go on isn't loss", () => {
	const t = addReport(undefined, { target: "x", ip: "9", reached: true, hops: [hop(1, "1"), hop(2, "2", 1), hop(3, ""), hop(4, "9")] })
	const hops = shownHops(t)
	expect(realLoss(hops, 1)).toBe(0)
	expect(hops.map((_, i) => healthOf(hops, i))).toEqual(["good", "good", "unknown", "good"])
	const lost = shownHops(addReport(undefined, { target: "x", ip: "9", reached: true, hops: [hop(1, "1"), hop(2, "2", 1), hop(3, "9", 1)] }))
	expect(lost.map((_, i) => healthOf(lost, i))).toEqual(["good", "bad", "bad"])
})

test("a target that doesn't answer", () => {
	const t = addReport(undefined, report("9", false, "1", "2", "", "", ""))
	expect(shownHops(t).length).toBe(3)
	const g = traceGraph([t])
	expect(g.nodes.filter((n) => n.missing).length).toBe(1)
})

test("a router that can't deliver is one hop", () => {
	const t = addReport(undefined, report("9", false, "1", "2", "", "2", "2", "", ""))
	expect(shownHops(t).map((h) => h.hosts[0]?.ip)).toEqual(["1", "2"])
	const loop = addReport(undefined, report("9", false, "1", "2", "3", "2", "3"))
	expect(shownHops(loop).length).toBe(5)
})

test("shared hops are one node, and no two are in one place", () => {
	const traces = [report("7", true, "1", "2", "7"), report("8", true, "1", "3", "", "8"), report("9", true, "1", "2", "", "9")].map((r) => addReport(undefined, r))
	const g = traceGraph(traces)
	expect(g.nodes.find((n) => n.ip === "1")?.via.length).toBe(3)
	expect(g.nodes.find((n) => n.ip === "2")?.via.length).toBe(2)
	expect(new Set(g.nodes.map((n) => `${n.col}|${n.y}`)).size).toBe(g.nodes.length)
	expect(g.edges.length).toBe(3 + 4 + 4)
	expect(g.cols).toBe(5)
})

test("wires straight to the targets", () => {
	// the short one is on top, the long one in the middle would cross the lowest
	const traces = [report("7", true, "1", "2", "7"), report("8", true, "1", "3", "4", "5", "6", "8"), report("9", false, "1", "9a")].map((r) => addReport(undefined, r))
	const g = traceGraph(traces)
	const rails = traceRails(g, traces)
	expect(rails.map((r) => r.trace).sort()).toEqual([0, 1, 2])
	for (const r of rails.filter((r) => r.trace < 2)) expect(g.nodes.find((n) => n.key === r.to)?.ip).toBe(traces[r.trace].ip)
	expect(new Set(rails.map((r) => `${r.top}|${r.row}`)).size).toBe(3)
	// also to a target that doesn't answer, but not when nothing does
	expect(rails.find((r) => r.trace === 2)?.to).toBe("end|2")
	const silent = addReport(undefined, report("9", false, "", ""))
	expect(traceRails(traceGraph([silent]), [silent])).toEqual([])
})

test("hops that part and meet again don't cover each other", () => {
	const g = traceGraph([report("90", true, "1", "5a", "6", "90"), report("91", false, "1", "5b", "6b", "9b"), report("92", true, "1", "5b", "6", "92")].map((r) => addReport(undefined, r)))
	for (const a of g.nodes) for (const b of g.nodes) if (a !== b && a.col === b.col) expect(Math.abs(a.y - b.y)).toBeGreaterThanOrEqual(0.9)
})
