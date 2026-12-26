import { type IperfResult, iperf3, openSocket } from "@/lib/iperf3"

/** Runs a test off the page's own thread (fork addition): at gigabits it would leave no time for clicks. */

export interface WorkerJob {
	url: string
	seconds: number
	streams: number
	reverse: boolean
}
export type WorkerNews = { bytes: number; at: number } | { result: IperfResult } | { error: string }

const post = (news: WorkerNews) => (self as unknown as Worker).postMessage(news)

self.onmessage = (e: MessageEvent<WorkerJob>) => {
	const { url, ...job } = e.data
	iperf3({
		...job,
		connect: () => openSocket(url, 15_000),
		onProgress: (bytes, at) => post({ bytes, at }),
		signal: new AbortController().signal, // it is stopped by ending the worker
	}).then(
		(result) => post({ result }),
		(err) => post({ error: err instanceof Error ? err.message : String(err) })
	)
}
