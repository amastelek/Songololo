import { expect, test } from "bun:test"
import { repeatFresh } from "./node-events"

const now = 100 * 60_000
const events = (...minutes: number[]) => minutes.map((m) => ({ at: now - m * 60_000, id: m }))
const ids = (...minutes: number[]) => repeatFresh(events(...minutes), now).map((e) => e.id)

test("what just happened comes again between the older events", () => {
	expect(ids(1, 2, 20, 21, 22, 23, 24, 25, 26)).toEqual([1, 2, 20, 21, 22, 23, 24, 1, 2, 25, 26])
	expect(ids(1, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29)).toEqual([1, 20, 21, 22, 23, 24, 1, 25, 26, 27, 28, 29])
})

test("a short list is short enough", () => {
	expect(ids(1, 20, 21)).toEqual([1, 20, 21])
	expect(ids(20, 21, 22, 23, 24, 25, 26)).toEqual([20, 21, 22, 23, 24, 25, 26])
	expect(ids()).toEqual([])
})

test("no more than five at a time", () => {
	expect(ids(1, 2, 3, 4, 5, 6, 7, 20, 21, 22, 23, 24)).toEqual([1, 2, 3, 4, 5, 6, 7, 20, 21, 22, 1, 2, 3, 4, 5, 23, 24])
})
