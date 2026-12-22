import { Trans, useLingui } from "@lingui/react/macro"
import { BinaryIcon, ExternalLinkIcon, FingerprintIcon, LoaderCircleIcon, RadarIcon, RefreshCwIcon, Trash2Icon } from "lucide-react"
import { useEffect, useState } from "react"
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button, buttonVariants } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { isReadOnlyUser, pb } from "@/lib/api"
import { cn } from "@/lib/utils"

/**
 * One Modbus or BACnet device (fork addition): read it now, scan its address again
 * (for a gateway: the meters behind it), and for Modbus read raw registers from any
 * unit through that address, to check a meter on a gateway's serial bus.
 */

export interface FieldDeviceSheetDevice {
	id: string
	protocol: "modbus" | "bacnet"
	system: string
	ip: string
	port: number
	unit: number
	instance: number
	vendor: string
	model: string
	name: string
	firmware: string
	mac: string
	maker: string
	status: "reading" | "online" | "offline"
	readings: { name: string; value: number; unit?: string }[] | null
	error: string
	first_seen: number
	last_seen: number
	last_reading: number
	checked: number
}

function errMsg(e: unknown) {
	const x = e as { response?: { message?: string }; message?: string }
	return x?.response?.message || x?.message || String(e)
}

const statusText = {
	reading: "bg-green-500",
	online: "bg-orange-500",
	offline: "bg-muted-foreground/40",
} as const

/** register presets: where common Schneider maps keep their basic readings */
const presets = [
	{ label: "3000", register: 3000, count: 40, hint: "PowerLogic PM5000/PM8000, iEM3000" },
	{ label: "1000", register: 1000, count: 40, hint: "older PowerLogic and Square D meters" },
]

function hex(v: number) {
	return "0x" + v.toString(16).padStart(4, "0")
}

function f32(hi: number, lo: number) {
	const b = new DataView(new ArrayBuffer(4))
	b.setUint16(0, hi)
	b.setUint16(2, lo)
	const v = b.getFloat32(0)
	return Number.isFinite(v) && Math.abs(v) < 1e12 && (v === 0 || Math.abs(v) > 1e-6) ? +v.toPrecision(7) : null
}

function i16(v: number) {
	return v > 0x7fff ? v - 0x10000 : v
}

export function FieldDeviceSheet({
	device,
	open,
	setOpen,
	systemName,
	onChanged,
	onScanStarted,
	onDeleted,
}: {
	device: FieldDeviceSheetDevice
	open: boolean
	setOpen: (o: boolean) => void
	systemName: string
	onChanged: () => void
	onScanStarted: () => void
	onDeleted: () => void
}) {
	const { t } = useLingui()
	const readOnly = isReadOnlyUser()
	const modbus = device.protocol === "modbus"
	const [dev, setDev] = useState(device)
	const [busy, setBusy] = useState<"" | "read" | "scan" | "regs" | "ident">("")
	const [ident, setIdent] = useState<{ unit: number; lines: string[]; error?: string } | null>(null)
	const [msg, setMsg] = useState("")
	const [unit, setUnit] = useState(String(device.unit))
	const [register, setRegister] = useState("3000")
	const [count, setCount] = useState("20")
	const [fn, setFn] = useState("3")
	const [regs, setRegs] = useState<{ start: number; unit: number; values: number[] } | null>(null)
	const [regErr, setRegErr] = useState("")
	const [deleteOpen, setDeleteOpen] = useState(false)

	const remove = async () => {
		try {
			await pb.send(`/api/beszel/field/device/${dev.id}`, { method: "DELETE" })
			setOpen(false)
			onDeleted()
		} catch (e) {
			setMsg(errMsg(e))
		}
	}

	useEffect(() => {
		setDev(device)
		setUnit(String(device.unit))
	}, [device])

	const readNow = async () => {
		setBusy("read")
		setMsg("")
		try {
			const r = await pb.send<FieldDeviceSheetDevice>(`/api/beszel/field/device/${dev.id}/read`, { method: "POST" })
			setDev(r)
			onChanged()
			setMsg(r.status === "offline" ? t`No answer` : t`Read just now`)
		} catch (e) {
			setMsg(errMsg(e))
		} finally {
			setBusy("")
		}
	}

	const scanAddress = async () => {
		setBusy("scan")
		setMsg("")
		try {
			await pb.send(`/api/beszel/field/${dev.protocol}/scan`, {
				method: "POST",
				body: { system: dev.system, ip: dev.ip },
			})
			onScanStarted()
			setMsg(
				modbus
					? t`Scanning ${dev.ip}, with every serial address behind it; the progress shows on the page. A gateway can take a few minutes.`
					: t`Scanning ${dev.ip}; the progress shows on the page.`
			)
		} catch (e) {
			setMsg(errMsg(e))
		} finally {
			setBusy("")
		}
	}

	const identify = async () => {
		setBusy("ident")
		setIdent(null)
		try {
			const r = await pb.send<{ identity?: string[]; error?: string; unit: number }>(
				`/api/beszel/field/device/${dev.id}/identify`,
				{ method: "POST", body: { unit: Number(unit) } }
			)
			setIdent({ unit: r.unit, lines: r.identity ?? [], error: r.error })
		} catch (e) {
			setIdent({ unit: Number(unit), lines: [], error: errMsg(e) })
		} finally {
			setBusy("")
		}
	}

	const readRegisters = async () => {
		setBusy("regs")
		setRegErr("")
		setRegs(null)
		try {
			const start = Number(register)
			const r = await pb.send<{ registers?: number[]; error?: string; unit: number }>(
				`/api/beszel/field/device/${dev.id}/registers`,
				{ method: "POST", body: { unit: Number(unit), register: start, count: Number(count), function: Number(fn) } }
			)
			if (r.error) setRegErr(r.error)
			if (r.registers?.length) setRegs({ start, unit: r.unit, values: r.registers })
		} catch (e) {
			setRegErr(errMsg(e))
		} finally {
			setBusy("")
		}
	}

	const gateway = modbus && /EGX|link ?150|com'?x|ECI ?850|TCSEGW|gateway/i.test(dev.model)
	const title = dev.name || dev.model || dev.vendor || dev.maker || t`Unknown device`
	const when = (ms: number) => (ms ? new Date(ms).toLocaleString() : "—")

	return (
		<Sheet open={open} onOpenChange={setOpen}>
			<SheetContent className="w-full sm:max-w-2xl overflow-y-auto">
				<SheetHeader>
					<SheetTitle className="flex items-center gap-2">
						<span className={cn("inline-block size-2.5 rounded-full", statusText[dev.status] ?? statusText.offline)} />
						{title}
					</SheetTitle>
					<SheetDescription>{[dev.vendor || dev.maker, dev.firmware].filter(Boolean).join(" · ")}</SheetDescription>
				</SheetHeader>

				<div className="px-4 pb-6 space-y-6 text-sm">
					<dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1">
						<dt className="text-muted-foreground">
							<Trans>Address</Trans>
						</dt>
						<dd className="font-mono">
							<a
								href={`http://${dev.ip}`}
								target="_blank"
								rel="noopener noreferrer"
								className="inline-flex items-center gap-1 hover:underline"
								title={t`Open the device's web page`}
							>
								{dev.ip}
								<ExternalLinkIcon className="size-3.5" />
							</a>
							{dev.port && dev.port !== (modbus ? 502 : 47808)
								? ` (${modbus ? "Modbus" : "BACnet"} port ${dev.port})`
								: ""}
						</dd>
						<dt className="text-muted-foreground">{modbus ? <Trans>Unit</Trans> : <Trans>Device</Trans>}</dt>
						<dd>{modbus ? dev.unit : dev.instance}</dd>
						{dev.mac && (
							<>
								<dt className="text-muted-foreground">MAC</dt>
								<dd className="font-mono">{dev.mac}</dd>
							</>
						)}
						<dt className="text-muted-foreground">
							<Trans>Agent</Trans>
						</dt>
						<dd>{systemName}</dd>
						<dt className="text-muted-foreground">
							<Trans>Last answer</Trans>
						</dt>
						<dd>{when(dev.last_seen)}</dd>
						<dt className="text-muted-foreground">
							<Trans>Last reading</Trans>
						</dt>
						<dd>{when(dev.last_reading)}</dd>
						<dt className="text-muted-foreground">
							<Trans>Checked</Trans>
						</dt>
						<dd>{when(dev.checked)}</dd>
					</dl>

					{dev.status === "offline" && dev.error && <p className="text-red-600 dark:text-red-400">{dev.error}</p>}

					{dev.readings && dev.readings.length > 0 && (
						<div className="flex flex-wrap gap-x-5 gap-y-1">
							{dev.readings.map((r) => (
								<span key={r.name} className="whitespace-nowrap">
									<span className="text-muted-foreground">{r.name}</span>{" "}
									<span className={cn("tabular-nums font-medium", dev.status === "offline" && "opacity-60")}>
										{r.value}
										{r.unit ? ` ${r.unit}` : ""}
									</span>
								</span>
							))}
						</div>
					)}

					<div className="flex flex-wrap gap-2">
						<Button variant="outline" onClick={readNow} disabled={readOnly || busy !== ""}>
							{busy === "read" ? (
								<LoaderCircleIcon className="me-2 size-4 animate-spin" />
							) : (
								<RefreshCwIcon className="me-2 size-4" />
							)}
							<Trans>Read now</Trans>
						</Button>
						<Button variant="outline" onClick={scanAddress} disabled={readOnly || busy !== ""}>
							{busy === "scan" ? (
								<LoaderCircleIcon className="me-2 size-4 animate-spin" />
							) : (
								<RadarIcon className="me-2 size-4" />
							)}
							<Trans>Scan this address</Trans>
						</Button>
						<Button
							variant="outline"
							className="ms-auto text-red-600 dark:text-red-400"
							onClick={() => setDeleteOpen(true)}
							disabled={readOnly || busy !== ""}
						>
							<Trash2Icon className="me-2 size-4" />
							<Trans>Delete</Trans>
						</Button>
					</div>
					<AlertDialog open={deleteOpen} onOpenChange={setDeleteOpen}>
						<AlertDialogContent>
							<AlertDialogHeader>
								<AlertDialogTitle>
									<Trans>
										Delete {title} at {dev.ip}?
									</Trans>
								</AlertDialogTitle>
								<AlertDialogDescription>
									<Trans>
										It leaves the list with its readings. If it still answers, the next scan of that address finds it
										again.
									</Trans>
								</AlertDialogDescription>
							</AlertDialogHeader>
							<AlertDialogFooter>
								<AlertDialogCancel>
									<Trans>Cancel</Trans>
								</AlertDialogCancel>
								<AlertDialogAction className={cn(buttonVariants({ variant: "destructive" }))} onClick={remove}>
									<Trans>Delete</Trans>
								</AlertDialogAction>
							</AlertDialogFooter>
						</AlertDialogContent>
					</AlertDialog>
					{msg && <p className="text-muted-foreground">{msg}</p>}

					{modbus && dev.status !== "reading" && (
						<div className="rounded-md border border-amber-500/50 bg-amber-500/10 p-3 text-amber-700 dark:text-amber-300">
							{gateway ? (
								<Trans>
									No readings? Check that the meters on this gateway's serial bus are switched on. Most are 2-wire
									RS-485 meters, powered separately from the gateway: when they are off, the gateway answers but every
									serial address stays silent.
								</Trans>
							) : (
								<Trans>
									No readings? Check that the meter is switched on. Meters behind a gateway are 2-wire RS-485 meters,
									powered separately from it: when they are off, the gateway answers but they don't.
								</Trans>
							)}
						</div>
					)}

					{gateway && (
						<div className="rounded-md border p-3 space-y-2 text-muted-foreground">
							<p className="font-medium text-foreground">
								<Trans>Checking the gateway's serial side</Trans>
							</p>
							<p>
								<Trans>
									Open http://{dev.ip} in a browser and sign in to the gateway. Under its setup pages, the serial port
									settings (baud rate, parity, 2- or 4-wire, response timeout) must match every meter on that bus. Its
									diagnostics pages show serial statistics, and can read a device's registers through the serial port,
									like the reader below. Menu names differ between firmware versions.
								</Trans>
							</p>
							<p>
								<Trans>
									With the reader below: pick a meter's serial address as the unit. "No answer from that serial address"
									for every unit means the meters are switched off, or the bus settings or wiring are wrong; an
									"illegal data address" means the meter answers, but has no register there: try the other preset.
									"The gateway got its own request back" means its serial port is set to 4-wire on a 2-wire bus.
								</Trans>
							</p>
						</div>
					)}

					{modbus && (
						<div className="space-y-3">
							<h3 className="font-medium flex items-center gap-2">
								<BinaryIcon className="size-4" />
								<Trans>Read registers</Trans>
							</h3>
							<div className="flex flex-wrap items-end gap-3">
								<div className="space-y-1">
									<Label htmlFor="fd-unit">
										<Trans>Unit</Trans>
									</Label>
									<Input
										id="fd-unit"
										className="w-20"
										inputMode="numeric"
										value={unit}
										onChange={(e) => setUnit(e.target.value)}
									/>
								</div>
								<div className="space-y-1">
									<Label htmlFor="fd-reg">
										<Trans>Register</Trans>
									</Label>
									<Input
										id="fd-reg"
										className="w-24"
										inputMode="numeric"
										value={register}
										onChange={(e) => setRegister(e.target.value)}
									/>
								</div>
								<div className="space-y-1">
									<Label htmlFor="fd-count">
										<Trans>Count</Trans>
									</Label>
									<Input
										id="fd-count"
										className="w-20"
										inputMode="numeric"
										value={count}
										onChange={(e) => setCount(e.target.value)}
									/>
								</div>
								<div className="space-y-1">
									<Label>
										<Trans>Function</Trans>
									</Label>
									<Select value={fn} onValueChange={setFn}>
										<SelectTrigger className="w-36">
											<SelectValue />
										</SelectTrigger>
										<SelectContent>
											<SelectItem value="3">{t`3 · holding`}</SelectItem>
											<SelectItem value="4">{t`4 · input`}</SelectItem>
										</SelectContent>
									</Select>
								</div>
								<Button onClick={readRegisters} disabled={readOnly || busy !== ""}>
									{busy === "regs" && <LoaderCircleIcon className="me-2 size-4 animate-spin" />}
									<Trans>Read</Trans>
								</Button>
								<Button
									variant="outline"
									onClick={identify}
									disabled={readOnly || busy !== ""}
									title={t`Ask this unit what it is (Modbus functions 43 and 17)`}
								>
									{busy === "ident" ? (
										<LoaderCircleIcon className="me-2 size-4 animate-spin" />
									) : (
										<FingerprintIcon className="me-2 size-4" />
									)}
									<Trans>Identify</Trans>
								</Button>
							</div>
							<div className="flex flex-wrap gap-2 text-xs text-muted-foreground items-center">
								<Trans>Presets:</Trans>
								{presets.map((p) => (
									<button
										key={p.label}
										type="button"
										className="rounded border px-2 py-0.5 hover:bg-accent"
										title={p.hint}
										onClick={() => {
											setRegister(String(p.register))
											setCount(String(p.count))
										}}
									>
										{p.label} · {p.hint}
									</button>
								))}
							</div>
							<p className="text-xs text-muted-foreground">
								<Trans>
									Registers are numbered from 1, as Schneider's register lists print them. Unit 255 is the device at
									this address itself; 1 to 247 are serial addresses behind a gateway.
								</Trans>
							</p>
							{ident && (
								<div className="rounded-md border p-3 space-y-1">
									<div className="font-medium">
										<Trans>Unit {ident.unit} says</Trans>
									</div>
									{ident.error && <p className="text-red-600 dark:text-red-400">{ident.error}</p>}
									{ident.lines.map((l, i) => (
										<div key={i} className="font-mono text-xs break-all">
											{l}
										</div>
									))}
								</div>
							)}
							{regErr && <p className="text-red-600 dark:text-red-400">{regErr}</p>}
							{regs && (
								<div className="overflow-x-auto rounded-md border">
									<table className="w-full text-xs tabular-nums">
										<thead>
											<tr className="border-b text-left [&>th]:px-2 [&>th]:py-1.5 [&>th]:font-medium [&>th]:text-muted-foreground">
												<th>
													<Trans>Register</Trans>
												</th>
												<th>hex</th>
												<th>uint16</th>
												<th>int16</th>
												<th title={t`This register and the next as one 32-bit value`}>uint32</th>
												<th title={t`This register and the next as a float`}>float32</th>
											</tr>
										</thead>
										<tbody>
											{regs.values.map((v, i) => {
												const next = regs.values[i + 1]
												const has = next !== undefined
												return (
													<tr key={i} className="border-b last:border-0 [&>td]:px-2 [&>td]:py-1">
														<td>{regs.start + i}</td>
														<td className="font-mono">{hex(v)}</td>
														<td>{v}</td>
														<td>{i16(v)}</td>
														<td>{has ? v * 65536 + next : ""}</td>
														<td>{has ? (f32(v, next) ?? "") : ""}</td>
													</tr>
												)
											})}
										</tbody>
									</table>
								</div>
							)}
						</div>
					)}
				</div>
			</SheetContent>
		</Sheet>
	)
}
