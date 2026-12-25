/**
 * An iperf3 client for the browser (fork addition). It speaks the protocol of iperf3 3.x
 * (esnet/iperf, src/iperf_client_api.c) over WebSockets, each of which the agent joins to a TCP
 * connection to its iperf3 server (internal/wspipe). The first one is the control connection.
 */

const TEST_START = 1
const TEST_RUNNING = 2
const TEST_END = 4
const PARAM_EXCHANGE = 9
const CREATE_STREAMS = 10
const SERVER_TERMINATE = 11
const EXCHANGE_RESULTS = 13
const DISPLAY_RESULTS = 14
const IPERF_DONE = 16
const ACCESS_DENIED = -1
const SERVER_ERROR = -2

const BLOCK = 128 * 1024

export interface IperfOptions {
	/** opens one more connection to the server */
	connect: () => Promise<WebSocket>
	seconds: number
	streams: number
	/** true: the server sends */
	reverse: boolean
	/** the bytes so far and the seconds since the start, some ten times a second */
	onProgress: (bytes: number, seconds: number) => void
	signal: AbortSignal
}
export interface IperfResult {
	bytes: number
	seconds: number
}

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms))

/** a WebSocket that is open, or an error */
export function openSocket(url: string, timeout: number): Promise<WebSocket> {
	return new Promise((resolve, reject) => {
		const ws = new WebSocket(url)
		ws.binaryType = "arraybuffer"
		const timer = setTimeout(() => {
			ws.onopen = ws.onerror = null
			ws.close()
			reject(new Error("timeout"))
		}, timeout)
		ws.onopen = () => {
			clearTimeout(timer)
			ws.onerror = null
			resolve(ws)
		}
		ws.onerror = () => {
			clearTimeout(timer)
			reject(new Error("no connection"))
		}
	})
}

/** reads a WebSocket as the stream of bytes that it carries */
class Stream {
	private parts: Uint8Array[] = []
	private size = 0
	private wake?: () => void
	private ended = false

	constructor(readonly ws: WebSocket) {
		ws.onmessage = (e) => {
			const part = new Uint8Array(e.data as ArrayBuffer)
			this.parts.push(part)
			this.size += part.length
			this.wake?.()
		}
		ws.onclose = () => {
			this.ended = true
			this.wake?.()
		}
	}

	async read(n: number, timeout = 15_000): Promise<Uint8Array> {
		const until = Date.now() + timeout
		while (this.size < n) {
			if (this.ended) throw new Error("The connection to iperf3 was closed")
			const left = until - Date.now()
			if (left <= 0) throw new Error("iperf3 doesn't answer")
			await new Promise<void>((r) => {
				const timer = setTimeout(r, left)
				this.wake = () => {
					clearTimeout(timer)
					r()
				}
			})
			this.wake = undefined
		}
		const out = new Uint8Array(n)
		let at = 0
		while (at < n) {
			const part = this.parts[0]
			const take = Math.min(part.length, n - at)
			out.set(part.subarray(0, take), at)
			at += take
			if (take === part.length) this.parts.shift()
			else this.parts[0] = part.subarray(take)
		}
		this.size -= n
		return out
	}

	async readState(timeout?: number) {
		return new Int8Array((await this.read(1, timeout)).buffer)[0]
	}

	async readJson() {
		const size = new DataView((await this.read(4)).buffer).getUint32(0)
		if (size > 1 << 20) throw new Error("iperf3 sent something else than expected")
		return JSON.parse(new TextDecoder().decode(await this.read(size)))
	}

	sendState(state: number) {
		this.ws.send(new Int8Array([state]))
	}

	sendJson(value: unknown) {
		const text = new TextEncoder().encode(JSON.stringify(value))
		const all = new Uint8Array(4 + text.length)
		new DataView(all.buffer).setUint32(0, text.length)
		all.set(text, 4)
		this.ws.send(all)
	}
}

/** the ids iperf3 gives to its streams: 1, 3, 4, 5... */
export const streamId = (i: number) => (i ? i + 2 : 1)

/** 36 characters and a 0, the same on all connections of a test */
function cookie() {
	const letters = "abcdefghijklmnopqrstuvwxyz234567"
	const random = crypto.getRandomValues(new Uint8Array(36))
	return new TextEncoder().encode(`${Array.from(random, (b) => letters[b % 32]).join("")}\0`)
}

export async function iperf3({ connect, seconds, streams, reverse, onProgress, signal }: IperfOptions): Promise<IperfResult> {
	const name = cookie()
	const control = new Stream(await connect())
	const data: WebSocket[] = []
	const stop = () => {
		for (const ws of [...data, control.ws]) ws.close()
	}
	signal.addEventListener("abort", stop)
	/** the next state, which has to be the one that is expected */
	const expect = async (want: number, timeout?: number) => {
		for (;;) {
			const state = await control.readState(timeout)
			if (state === want) return
			if (state === ACCESS_DENIED) throw new Error("iperf3 is busy with another test")
			if (state === SERVER_ERROR) {
				const v = new DataView((await control.read(8)).buffer)
				throw new Error(`iperf3 reports error ${v.getInt32(0)}`)
			}
			if (state === SERVER_TERMINATE) throw new Error("iperf3 was stopped")
			if (state !== TEST_START) throw new Error("iperf3 did something else than expected")
		}
	}
	try {
		control.ws.send(name)
		await expect(PARAM_EXCHANGE)
		control.sendJson({
			tcp: true,
			omit: 0,
			time: seconds,
			num: 0,
			blockcount: 0,
			parallel: streams,
			...(reverse && { reverse: true }),
			len: BLOCK,
			pacing_timer: 1000,
			client_version: "3.22.2",
		})
		await expect(CREATE_STREAMS)
		const got = new Array<number>(streams).fill(0)
		for (let i = 0; i < streams; i++) {
			const ws = await connect()
			ws.onmessage = (e) => {
				got[i] += (e.data as ArrayBuffer).byteLength
			}
			data.push(ws)
			ws.send(name)
		}
		await expect(TEST_RUNNING)

		const begin = performance.now()
		const passed = () => (performance.now() - begin) / 1000
		const sent = new Array<number>(streams).fill(0)
		const total = () => (reverse ? got.reduce((a, b) => a + b, 0) : sent.reduce((a, b, i) => a + b - data[i].bufferedAmount, 0))
		let running = true
		if (!reverse) {
			const block = new Uint8Array(BLOCK)
			for (let at = 0; at < BLOCK; at += 65536) crypto.getRandomValues(block.subarray(at, at + 65536))
			data.forEach((ws, i) => {
				const push = () => {
					if (!running || ws.readyState !== WebSocket.OPEN) return
					// enough for some 50 ms, so that not much is on its way when the time is over
					const rate = (sent[i] - ws.bufferedAmount) / Math.max(passed(), 0.1)
					const full = Math.min(16 << 20, Math.max(2 * BLOCK, rate * 0.05))
					while (ws.bufferedAmount < full) {
						ws.send(block)
						sent[i] += BLOCK
					}
					setTimeout(push, 0)
				}
				push()
			})
		}
		while (passed() < seconds) {
			await sleep(100)
			if (signal.aborted) throw new Error("stopped")
			if (control.ws.readyState !== WebSocket.OPEN) throw new Error("The connection to iperf3 was closed")
			onProgress(total(), passed())
		}
		running = false
		const time = passed()
		const bytes = total()
		control.sendState(TEST_END)
		await expect(EXCHANGE_RESULTS)
		control.sendJson({
			cpu_util_total: 0,
			cpu_util_user: 0,
			cpu_util_system: 0,
			sender_has_retransmits: reverse ? -1 : 0,
			streams: data.map((_, i) => ({
				id: streamId(i),
				bytes: reverse ? got[i] : sent[i],
				retransmits: -1,
				jitter: 0,
				errors: 0,
				omitted_errors: 0,
				packets: 0,
				omitted_packets: 0,
				start_time: 0,
				end_time: time,
			})),
		})
		const theirs = (await control.readJson()) as { streams?: { bytes: number; start_time?: number; end_time?: number }[] }
		await expect(DISPLAY_RESULTS)
		control.sendState(IPERF_DONE)
		await sleep(50)
		if (reverse || !theirs.streams?.length) return { bytes, seconds: time }
		// what arrived counts, and that is what the server says
		const arrived = theirs.streams.reduce((a, s) => a + s.bytes, 0)
		const longest = Math.max(...theirs.streams.map((s) => (s.end_time ?? time) - (s.start_time ?? 0)))
		return { bytes: arrived, seconds: longest > 0 ? longest : time }
	} finally {
		signal.removeEventListener("abort", stop)
		stop()
	}
}
