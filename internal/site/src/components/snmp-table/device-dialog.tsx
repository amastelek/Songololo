import { Trans, useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { LoaderCircleIcon } from "lucide-react"
import type { ClientResponseError } from "pocketbase"
import { useEffect, useState } from "react"
import { Button } from "@/components/ui/button"
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { useToast } from "@/components/ui/use-toast"
import { pb } from "@/lib/api"
import { type PlaceRecord, locationOf } from "@/lib/buildings"
import { formatKwh, formatLabels, formatValue, formatWatts, parseLabels, testSnmpTarget } from "@/lib/snmp"
import { parseLocation } from "@/lib/snmp-location"
import { $systems } from "@/lib/stores"
import type { SnmpDeviceRecord, SnmpVersion } from "@/types"

type FormValues = Omit<SnmpDeviceRecord, "id" | "labels" | "collectionId" | "collectionName"> & {
	labelsText: string
}

const empty: FormValues = {
	system: "",
	name: "",
	host: "",
	port: 0,
	version: "2c",
	community: "public",
	user: "",
	authProto: "",
	authPass: "",
	privProto: "",
	privPass: "",
	context: "",
	interval: 60,
	timeout: 0,
	modbusUnit: 0,
	modbusReg: 0,
	modbusType: "",
	modbusScale: 0,
	skipInterfaces: false,
	enabled: true,
	notes: "",
	location: "",
	labelsText: "",
}

/** Systems whose agent can poll SNMP, for the agent select */
function useSnmpSystems() {
	const systems = useStore($systems)
	return systems.filter((s) => s.info?.snc).sort((a, b) => a.name.localeCompare(b.name))
}

export function SnmpDeviceDialog({
	open,
	setOpen,
	device,
	systemId,
	onSaved,
}: {
	open: boolean
	setOpen: (open: boolean) => void
	/** edit this device; add a new one when missing */
	device?: SnmpDeviceRecord | null
	/** preselected agent for new devices */
	systemId?: string
	onSaved?: () => void
}) {
	const { t } = useLingui()
	const { toast } = useToast()
	const systems = useSnmpSystems()
	const [v, setV] = useState<FormValues>(empty)
	const [ownPlace, setOwnPlace] = useState(false)
	const known = useKnownLocations(open && ownPlace)
	const [saving, setSaving] = useState(false)
	const [testing, setTesting] = useState(false)
	const [testResult, setTestResult] = useState<Record<string, any> | null>(null)

	useEffect(() => {
		if (!open) return
		setTestResult(null)
		setOwnPlace(!!device?.location)
		if (device) {
			setV({ ...empty, ...device, authPass: "", privPass: "", labelsText: formatLabels(device.labels) })
		} else {
			setV({ ...empty, system: systemId || systems[0]?.id || "" })
		}
	}, [open, device, systemId])

	const set = <K extends keyof FormValues>(key: K, value: FormValues[K]) => setV((cur) => ({ ...cur, [key]: value }))

	function payload() {
		const { labelsText, ...rest } = v
		const data: Record<string, unknown> = {
			...rest,
			host: v.host.trim(),
			name: v.name.trim() || v.host.trim(),
			port: Number(v.port) || 0,
			interval: Number(v.interval) || 0,
			timeout: Number(v.timeout) || 0,
			modbusUnit: Number(v.modbusUnit) || 0,
			modbusReg: Number(v.modbusReg) || 0,
			modbusScale: Number(v.modbusScale) || 0,
			labels: parseLabels(labelsText),
			location: ownPlace ? v.location.trim() : "",
		}
		delete data.reported // the hub's
		// passwords are hidden by the API; only send them when typed
		if (!v.authPass) delete data.authPass
		if (!v.privPass) delete data.privPass
		return data
	}

	async function save() {
		if (!v.system || !v.host.trim()) {
			toast({ title: t`Agent and host are required`, variant: "destructive" })
			return
		}
		setSaving(true)
		try {
			if (device) {
				await pb.collection("snmp_devices").update(device.id, payload())
			} else {
				await pb.collection("snmp_devices").create(payload())
			}
			toast({ title: device ? t`Device updated` : t`Device added` })
			setOpen(false)
			onSaved?.()
		} catch (e) {
			const err = e as ClientResponseError
			const fieldErr = Object.entries(err?.response?.data || {})
				.map(([k, d]: [string, any]) => `${k}: ${d?.message}`)
				.join(", ")
			toast({ title: t`Failed to save device`, description: fieldErr || err?.message, variant: "destructive" })
		} finally {
			setSaving(false)
		}
	}

	async function test() {
		if (!v.system || !v.host.trim()) return
		setTesting(true)
		setTestResult(null)
		try {
			const res = await testSnmpTarget(v.system, payload() as Partial<SnmpDeviceRecord>, device?.id)
			setTestResult(res)
		} catch (e) {
			setTestResult({ Status: "error", Error: (e as Error)?.message })
		} finally {
			setTesting(false)
		}
	}

	const isV3 = v.version === "3"
	const reported = v.reported || t`Not defined`
	const isModbus = v.version === "modbus"

	return (
		<Dialog open={open} onOpenChange={setOpen}>
			<DialogContent className="max-w-2xl max-h-[92vh] overflow-y-auto">
				<DialogHeader>
					<DialogTitle>{device ? <Trans>Edit SNMP device</Trans> : <Trans>Add SNMP device</Trans>}</DialogTitle>
					<DialogDescription>
						<Trans>The selected agent polls the device from its network and reports it as an SNMP node.</Trans>
					</DialogDescription>
				</DialogHeader>
				<div className="grid sm:grid-cols-2 gap-x-4 gap-y-3">
					<div className="grid gap-1.5">
						<Label>
							<Trans>Polled by agent</Trans>
						</Label>
						<Select value={v.system} onValueChange={(val) => set("system", val)}>
							<SelectTrigger>
								<SelectValue placeholder={t`Select a system`} />
							</SelectTrigger>
							<SelectContent>
								{systems.map((s) => (
									<SelectItem key={s.id} value={s.id}>
										{s.name}
									</SelectItem>
								))}
							</SelectContent>
						</Select>
						{!systems.length && (
							<p className="text-xs text-destructive">
								<Trans>No connected agent has the SNMP poller. Install the SNMP build of the agent.</Trans>
							</p>
						)}
					</div>
					<div className="grid gap-1.5">
						<Label>
							<Trans>Protocol</Trans>
						</Label>
						<Select value={v.version} onValueChange={(val) => set("version", val as SnmpVersion)}>
							<SelectTrigger>
								<SelectValue />
							</SelectTrigger>
							<SelectContent>
								<SelectItem value="2c">SNMP v2c</SelectItem>
								<SelectItem value="1">SNMP v1</SelectItem>
								<SelectItem value="3">SNMP v3</SelectItem>
								<SelectItem value="modbus">Modbus TCP (PowerLogic meter)</SelectItem>
							</SelectContent>
						</Select>
					</div>
					<div className="grid gap-1.5">
						<Label>
							<Trans>Name</Trans>
						</Label>
						<Input value={v.name} placeholder={v.host || "crac-01"} onChange={(e) => set("name", e.target.value)} />
					</div>
					<div className="grid gap-1.5">
						<Label>
							<Trans>Host / IP</Trans>
						</Label>
						<Input value={v.host} placeholder="10.0.0.20" onChange={(e) => set("host", e.target.value)} />
					</div>
					{!isV3 && !isModbus && (
						<div className="grid gap-1.5">
							<Label>
								<Trans>Community</Trans>
							</Label>
							<Input value={v.community} onChange={(e) => set("community", e.target.value)} />
						</div>
					)}
					<div className="grid gap-1.5">
						<Label>
							<Trans>Port</Trans>
						</Label>
						<Input
							type="number"
							value={v.port || ""}
							placeholder={isModbus ? "502" : "161"}
							onChange={(e) => set("port", Number(e.target.value))}
						/>
					</div>
					{isV3 && (
						<>
							<div className="grid gap-1.5">
								<Label>
									<Trans>User</Trans>
								</Label>
								<Input value={v.user} onChange={(e) => set("user", e.target.value)} />
							</div>
							<div className="grid gap-1.5">
								<Label>
									<Trans>Context</Trans>
								</Label>
								<Input value={v.context} onChange={(e) => set("context", e.target.value)} />
							</div>
							<div className="grid gap-1.5">
								<Label>
									<Trans>Authentication</Trans>
								</Label>
								<Select
									value={v.authProto || "none"}
									onValueChange={(val) => set("authProto", (val === "none" ? "" : val) as FormValues["authProto"])}
								>
									<SelectTrigger>
										<SelectValue />
									</SelectTrigger>
									<SelectContent>
										{["none", "MD5", "SHA", "SHA224", "SHA256", "SHA384", "SHA512"].map((p) => (
											<SelectItem key={p} value={p}>
												{p}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							</div>
							<div className="grid gap-1.5">
								<Label>
									<Trans>Auth password</Trans>
								</Label>
								<Input
									type="password"
									value={v.authPass}
									placeholder={device ? t`unchanged` : ""}
									onChange={(e) => set("authPass", e.target.value)}
								/>
							</div>
							<div className="grid gap-1.5">
								<Label>
									<Trans>Privacy</Trans>
								</Label>
								<Select
									value={v.privProto || "none"}
									onValueChange={(val) => set("privProto", (val === "none" ? "" : val) as FormValues["privProto"])}
								>
									<SelectTrigger>
										<SelectValue />
									</SelectTrigger>
									<SelectContent>
										{["none", "DES", "AES", "AES192", "AES256", "AES192C", "AES256C"].map((p) => (
											<SelectItem key={p} value={p}>
												{p}
											</SelectItem>
										))}
									</SelectContent>
								</Select>
							</div>
							<div className="grid gap-1.5">
								<Label>
									<Trans>Privacy password</Trans>
								</Label>
								<Input
									type="password"
									value={v.privPass}
									placeholder={device ? t`unchanged` : ""}
									onChange={(e) => set("privPass", e.target.value)}
								/>
							</div>
						</>
					)}
					{isModbus && (
						<>
							<div className="grid gap-1.5">
								<Label>
									<Trans>Unit id</Trans>
								</Label>
								<Input
									type="number"
									value={v.modbusUnit || ""}
									placeholder="255"
									onChange={(e) => set("modbusUnit", Number(e.target.value))}
								/>
							</div>
							<div className="grid gap-1.5">
								<Label>
									<Trans>Energy register</Trans>
								</Label>
								<Input
									type="number"
									value={v.modbusReg || ""}
									placeholder="3204"
									onChange={(e) => set("modbusReg", Number(e.target.value))}
								/>
							</div>
							<div className="grid gap-1.5">
								<Label>
									<Trans>Register type</Trans>
								</Label>
								<Select
									value={v.modbusType || "int64"}
									onValueChange={(val) => set("modbusType", val as FormValues["modbusType"])}
								>
									<SelectTrigger>
										<SelectValue />
									</SelectTrigger>
									<SelectContent>
										<SelectItem value="int64">INT64 (Wh)</SelectItem>
										<SelectItem value="uint32">UINT32</SelectItem>
										<SelectItem value="float32">FLOAT32</SelectItem>
									</SelectContent>
								</Select>
							</div>
							<div className="grid gap-1.5">
								<Label>
									<Trans>Scale to kWh</Trans>
								</Label>
								<Input
									type="number"
									step="any"
									value={v.modbusScale || ""}
									placeholder="0.001"
									onChange={(e) => set("modbusScale", Number(e.target.value))}
								/>
							</div>
						</>
					)}
					<div className="grid gap-1.5">
						<Label>
							<Trans>Poll interval (seconds)</Trans>
						</Label>
						<Input type="number" value={v.interval || ""} placeholder="60" onChange={(e) => set("interval", Number(e.target.value))} />
					</div>
					<div className="grid gap-1.5">
						<Label>
							<Trans>Timeout (seconds)</Trans>
						</Label>
						<Input type="number" value={v.timeout || ""} placeholder="3" onChange={(e) => set("timeout", Number(e.target.value))} />
					</div>
					{!isModbus && (
						<div className="grid gap-1.5 sm:col-span-2">
							<Label>
								<Trans>pCOWeb labels (Airedale), one per line: A1=Return air temperature|C|0.1</Trans>
							</Label>
							<Textarea
								rows={3}
								className="font-mono text-xs"
								value={v.labelsText}
								placeholder={"A1=Return air temperature|C\nA2=Supply air temperature|C\nD5=Compressor 1 running"}
								onChange={(e) => set("labelsText", e.target.value)}
							/>
						</div>
					)}
					<div className="grid gap-1.5 sm:col-span-2">
						<div className="flex items-center gap-2">
							<Switch checked={ownPlace} onCheckedChange={setOwnPlace} id="snmp-place" />
							<Label htmlFor="snmp-place">
								<Trans>Override the location</Trans>
							</Label>
							<span className="text-xs text-muted-foreground truncate">
								{device && t`The device reports: ${reported}`}
							</span>
						</div>
						{ownPlace && (
							<>
								<Input
									value={v.location}
									list="snmp-locations"
									maxLength={255}
									placeholder="RandviewDC.CarrierHotel.JanitorRack"
									aria-label={t`Location`}
									onChange={(e) => set("location", e.target.value)}
								/>
								<datalist id="snmp-locations">
									{known.map((l) => (
										<option key={l} value={l} />
									))}
								</datalist>
								<LocationParts location={v.location} />
							</>
						)}
					</div>
					<div className="flex items-center gap-2">
						<Switch checked={v.enabled} onCheckedChange={(c) => set("enabled", c)} id="snmp-enabled" />
						<Label htmlFor="snmp-enabled">
							<Trans>Enabled</Trans>
						</Label>
					</div>
					{!isModbus && (
						<div className="flex items-center gap-2">
							<Switch checked={v.skipInterfaces} onCheckedChange={(c) => set("skipInterfaces", c)} id="snmp-noif" />
							<Label htmlFor="snmp-noif">
								<Trans>Skip interfaces</Trans>
							</Label>
						</div>
					)}
				</div>
				{testResult && <TestResult res={testResult} />}
				<DialogFooter className="gap-2">
					<Button variant="outline" onClick={test} disabled={testing || !v.system || !v.host.trim()}>
						{testing && <LoaderCircleIcon className="animate-spin size-4 me-2" />}
						<Trans>Test</Trans>
					</Button>
					<Button onClick={save} disabled={saving}>
						{saving && <LoaderCircleIcon className="animate-spin size-4 me-2" />}
						{device ? <Trans>Save</Trans> : <Trans>Add device</Trans>}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	)
}

/** the locations there are, to choose from */
function useKnownLocations(on: boolean) {
	const [list, setList] = useState<string[]>([])
	useEffect(() => {
		if (!on) return
		Promise.all([
			pb.collection("snmp_nodes").getFullList<{ location: string }>({ fields: "location", requestKey: null }),
			pb.collection("places").getFullList<PlaceRecord>({ requestKey: null }),
		])
			.then(([nodes, places]) => {
				const all = [...nodes.map((n) => n.location), ...places.filter((p) => p.area).map((p) => locationOf(p.building, p.area, p.placement))]
				const byKey = new Map(all.filter((l) => parseLocation(l)).map((l) => [l.toLowerCase(), l]))
				setList([...byKey.values()].sort((a, b) => a.localeCompare(b, undefined, { numeric: true })))
			})
			.catch(() => {})
	}, [on])
	return list
}

/** how a location is read, or what is wrong with it */
function LocationParts({ location }: { location: string }) {
	const { t } = useLingui()
	const l = parseLocation(location)
	if (!l)
		return (
			<p className={`text-xs ${location.trim() ? "text-amber-600 dark:text-amber-400" : "text-muted-foreground"}`}>
				<Trans>Write it as Building.Area.Placement</Trans>
			</p>
		)
	return (
		<p className="text-xs text-muted-foreground">
			{t`Building`}: {l.building} · {t`Area`}: {l.area || t`Not defined`} · {t`Placement`}: {l.placement || t`Not defined`}
		</p>
	)
}

/** Summary of a test poll (raw snmp.Node from the agent, Go field names) */
function TestResult({ res }: { res: Record<string, any> }) {
	const ok = res.Status === "up"
	const metrics: any[] = res.Metrics || []
	return (
		<div className={`rounded-md border p-3 text-sm ${ok ? "border-green-500/40" : "border-red-500/40"}`}>
			<div className="font-medium mb-1">
				{ok ? <Trans>Device answered</Trans> : <Trans>No answer</Trans>}
				{res.PollMs ? <span className="text-muted-foreground font-normal"> · {res.PollMs} ms</span> : null}
			</div>
			{res.Error && <div className="text-xs text-destructive mb-1 break-all">{res.Error}</div>}
			{ok && (
				<div className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-xs">
					{res.SysName && (<><span className="text-muted-foreground">sysName</span><span>{res.SysName}</span></>)}
					{res.SysDescr && (<><span className="text-muted-foreground">sysDescr</span><span className="break-all">{res.SysDescr}</span></>)}
					{res.Vendor && (<><span className="text-muted-foreground">Vendor</span><span>{res.Vendor} {res.Model}</span></>)}
					{res.Profiles?.length > 0 && (<><span className="text-muted-foreground">Detected</span><span>{res.Profiles.join(", ")}</span></>)}
					{res.Power !== undefined && (<><span className="text-muted-foreground">Power</span><span>{formatWatts(res.Power)}</span></>)}
					{res.Energy !== undefined && (<><span className="text-muted-foreground">Energy</span><span>{formatKwh(res.Energy)}</span></>)}
					{res.IfTotal ? (<><span className="text-muted-foreground">Interfaces</span><span>{res.IfUp} / {res.IfTotal} up</span></>) : null}
					<span className="text-muted-foreground">Values</span>
					<span>
						{metrics.length}
						{metrics.slice(0, 4).map((m) => ` · ${m.l} ${m.t || formatValue(m.v, m.u)}`)}
					</span>
				</div>
			)}
		</div>
	)
}
