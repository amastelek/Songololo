import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { PowerIcon } from "lucide-react"
import { type ReactNode, useEffect, useState } from "react"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"
import { Switch } from "@/components/ui/switch"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import { toast } from "@/components/ui/use-toast"
import { $features, type FeatureName, loadFeatures, setFeature } from "@/lib/features"
import { cn } from "@/lib/utils"

function featureLabel(name: FeatureName) {
	switch (name) {
		case "snmp":
			return t`SNMP polling`
		case "lldp":
			return t`LLDP / CDP neighbours`
		case "nodes":
			return t`the Nodes table`
		case "energy":
			return t`energy readings`
		case "cooling":
			return t`cooling readings`
		case "modbus":
			return t`Modbus scanning`
		case "bacnet":
			return t`BACnet scanning`
		case "speedtest":
			return t`internet speed tests`
		case "sensoralerts":
			return t`notifications of critical sensor alarms`
		case "iot":
			return t`camera polling`
		case "mqtt":
			return t`MQTT discovery`
	}
}

/** whether a feature is on; undefined until the switches have loaded (treated as on) */
export function useFeature(name: FeatureName): boolean | undefined {
	const st = useStore($features)
	useEffect(() => {
		loadFeatures()
	}, [])
	return st?.features[name]
}

/**
 * the on/off slider shown at the top of a feature's table. what names the work it stops, for
 * tables that also have sliders for display.
 */
export function FeatureSwitch({ name, what }: { name: FeatureName; what?: ReactNode }) {
	const st = useStore($features)
	const [saving, setSaving] = useState(false)
	useEffect(() => {
		loadFeatures()
	}, [])
	if (!st) return null
	const on = st.features[name] !== false
	const change = async (v: boolean) => {
		setSaving(true)
		try {
			await setFeature(name, v)
		} catch (e) {
			toast({ title: t`Error`, description: (e as Error).message, variant: "destructive" })
		} finally {
			setSaving(false)
		}
	}
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<span
					className={cn(
						"inline-flex items-center gap-1.5 text-xs font-normal text-muted-foreground align-middle",
						what && "gap-2 rounded-full border bg-muted/50 py-1 ps-3 pe-3"
					)}
				>
					{what && <PowerIcon className={cn("size-3.5", on ? "text-green-600 dark:text-green-500" : "text-red-500")} />}
					{what && <span className="font-medium text-foreground">{what}</span>}
					<Switch
						checked={on}
						disabled={!st.canEdit || saving}
						onCheckedChange={change}
						aria-label={on ? t`Switch off ${featureLabel(name)}` : t`Switch on ${featureLabel(name)}`}
					/>
					{on ? <Trans>On</Trans> : <Trans>Off</Trans>}
				</span>
			</TooltipTrigger>
			<TooltipContent>
				{!st.canEdit
					? t`Only users who can edit can switch this`
					: on
						? name === "sensoralerts"
							? t`Switch off ${featureLabel(name)}`
							: t`Switch off ${featureLabel(name)}: the work behind this table stops`
						: t`Switch on ${featureLabel(name)}`}
			</TooltipContent>
		</Tooltip>
	)
}

/** shows children while the feature is on, else a collapsed card with the switch */
export function FeatureGate({
	name,
	title,
	what,
	children,
}: {
	name: FeatureName
	title: ReactNode
	what?: ReactNode
	children: ReactNode
}) {
	const on = useFeature(name)
	if (on !== false) return <>{children}</>
	return (
		<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
			<CardHeader className="p-0 px-2 sm:px-1">
				<CardTitle className="mb-2 flex items-center gap-3">
					{title}
					<FeatureSwitch name={name} what={what} />
				</CardTitle>
				<CardDescription>
					<Trans>Switched off. Nothing is polled or collected for this table. Switch it on to start again.</Trans>
				</CardDescription>
			</CardHeader>
		</Card>
	)
}
