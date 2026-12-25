import { Trans, useLingui } from "@lingui/react/macro"
import { EyeIcon } from "lucide-react"
import { useMemo } from "react"
import { DeviceTypeIcon } from "@/components/snmp-table/device-type"
import { Switch } from "@/components/ui/switch"
import { deviceTypeLabels, snmpDeviceType } from "@/lib/snmp"
import type { SnmpNodeRecord } from "@/types"

/** category of devices whose type isn't known */
const OTHER = "other"

export const categoryOf = (n: SnmpNodeRecord) => {
	const type = snmpDeviceType(n)
	return deviceTypeLabels[type] ? type : OTHER
}

/**
 * One small slider per device category in the SNMP table (fork addition). These only choose
 * what the table shows, for this browser; the switch by the title is the one that stops the
 * polling. What is stored is the hidden categories, so a new kind of device shows up.
 */
export function CategorySliders({
	nodes,
	hidden,
	setHidden,
}: {
	nodes: SnmpNodeRecord[]
	hidden: string[]
	setHidden: (hidden: string[]) => void
}) {
	const { t } = useLingui()
	const counts = useMemo(() => {
		const m = new Map<string, number>()
		for (const n of nodes) m.set(categoryOf(n), (m.get(categoryOf(n)) ?? 0) + 1)
		return m
	}, [nodes])
	const categories = [...Object.keys(deviceTypeLabels), OTHER].filter((c) => counts.has(c))
	if (categories.length < 2 && !hidden.length) return null
	const shown = nodes.filter((n) => !hidden.includes(categoryOf(n))).length

	return (
		<div className="mb-3 sm:mb-4 flex flex-wrap items-center gap-x-5 gap-y-2.5 rounded-md border border-dashed px-3 py-2.5 text-sm">
			<span
				className="inline-flex items-center gap-1.5 text-muted-foreground"
				title={t`These sliders only change what this table shows. Hidden devices are still polled.`}
			>
				<EyeIcon className="size-4" />
				<Trans>Display</Trans>
			</span>
			{categories.map((c) => {
				const label = deviceTypeLabels[c]?.() ?? t`Other`
				const on = !hidden.includes(c)
				return (
					<label key={c} className="inline-flex items-center gap-1.5 cursor-pointer select-none">
						<Switch
							checked={on}
							onCheckedChange={(v) => setHidden(v ? hidden.filter((h) => h !== c) : [...hidden, c])}
							aria-label={t`Show ${label}`}
							className="h-4 w-7 data-[state=checked]:bg-sky-600 [&>span]:size-3 [&>span]:data-[state=checked]:translate-x-3 [&>span]:data-[state=checked]:rtl:-translate-x-3"
						/>
						<span className={on ? "inline-flex items-center gap-1.5" : "inline-flex items-center gap-1.5 opacity-50"}>
							{c !== OTHER && <DeviceTypeIcon type={c} className="size-4 text-muted-foreground" />}
							{label}
							<span className="text-xs text-muted-foreground tabular-nums">{counts.get(c)}</span>
						</span>
					</label>
				)
			})}
			<span className="ms-auto inline-flex items-center gap-3 text-xs text-muted-foreground">
				{shown < nodes.length && (
					<span className="tabular-nums">
						<Trans>
							{shown} of {nodes.length} shown, all still polled
						</Trans>
					</span>
				)}
				<button type="button" className="hover:text-foreground underline underline-offset-2" onClick={() => setHidden([])}>
					<Trans>All</Trans>
				</button>
				<button
					type="button"
					className="hover:text-foreground underline underline-offset-2"
					onClick={() => setHidden([...new Set([...hidden, ...categories])])}
				>
					<Trans>None</Trans>
				</button>
			</span>
		</div>
	)
}
