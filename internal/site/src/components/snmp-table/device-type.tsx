import {
	ArrowRightLeftIcon,
	BatteryChargingIcon,
	BrickWallIcon,
	CctvIcon,
	CpuIcon,
	GaugeIcon,
	HardDriveIcon,
	NetworkIcon,
	PlugZapIcon,
	PrinterIcon,
	RouterIcon,
	ServerIcon,
	SnowflakeIcon,
	ThermometerIcon,
	WifiIcon,
	ZapIcon,
	type LucideIcon,
} from "lucide-react"
import { deviceTypeLabels } from "@/lib/snmp"
import { cn } from "@/lib/utils"

/** an icon per device type (fork addition) */
export const deviceTypeIcons: Record<string, LucideIcon> = {
	router: RouterIcon,
	firewall: BrickWallIcon,
	switch: NetworkIcon,
	ap: WifiIcon,
	pdu: PlugZapIcon,
	power: ZapIcon,
	ups: BatteryChargingIcon,
	meter: GaugeIcon,
	cooling: SnowflakeIcon,
	sensor: ThermometerIcon,
	gateway: ArrowRightLeftIcon,
	printer: PrinterIcon,
	camera: CctvIcon,
	storage: HardDriveIcon,
	server: ServerIcon,
	plc: CpuIcon,
}

export function DeviceTypeIcon({ type, className }: { type: string; className?: string }) {
	const Icon = deviceTypeIcons[type]
	if (!Icon) return <span className={cn("size-4 shrink-0", className)} />
	return (
		<span title={deviceTypeLabels[type]?.()} className="shrink-0">
			<Icon className={cn("size-4 text-muted-foreground", className)} strokeWidth={1.75} />
		</span>
	)
}
