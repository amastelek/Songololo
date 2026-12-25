import { t } from "@lingui/core/macro"
import { Trans } from "@lingui/react/macro"
import { MapPinIcon, XIcon } from "lucide-react"
import { useMemo } from "react"
import { Button } from "@/components/ui/button"
import {
	DropdownMenu,
	DropdownMenuCheckboxItem,
	DropdownMenuContent,
	DropdownMenuLabel,
	DropdownMenuSeparator,
	DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip"
import {
	LEVELS,
	type LocationFilter,
	type LocationLevel,
	NO_LOCATION_FILTER,
	locationOptions,
	parseLocation,
	toggleLocation,
} from "@/lib/snmp-location"
import { cn } from "@/lib/utils"
import type { SnmpNodeRecord } from "@/types"

/** Building.Area.Placement from the SNMP location (fork addition) */

function levelLabel(level: LocationLevel, many = false) {
	switch (level) {
		case "building":
			return many ? t`Buildings` : t`Building`
		case "area":
			return many ? t`Areas` : t`Area`
		case "placement":
			return many ? t`Placements` : t`Placement`
	}
}

/** the pin by a node's name: where it is on hover, faint when that isn't known */
export function LocationIcon({ location }: { location?: string }) {
	const loc = parseLocation(location)
	return (
		<Tooltip>
			<TooltipTrigger asChild>
				<span
					className={cn("text-muted-foreground shrink-0 cursor-default", !loc && "opacity-35")}
					role="img"
					aria-label={`${t`Location`}: ${loc ? location : t`Not defined`}`}
				>
					<MapPinIcon className="size-4" />
				</span>
			</TooltipTrigger>
			<TooltipContent>
				<div className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5">
					{LEVELS.map((level) => (
						<div key={level} className="contents">
							<span className="text-muted-foreground">{levelLabel(level)}</span>
							<span className={loc?.[level] ? "font-medium" : "text-muted-foreground"}>{optionLabel(loc?.[level] ?? "")}</span>
						</div>
					))}
				</div>
				{!loc && location && (
					<div className="mt-1 text-xs text-muted-foreground">
						<Trans>The device says "{location}", not Building.Area.Placement</Trans>
					</div>
				)}
			</TooltipContent>
		</Tooltip>
	)
}

const optionLabel = (value: string) => value || t`Not defined`

/** the pin in the filter box: the buildings, areas and placements found, to tick */
export function LocationFilterMenu({
	nodes,
	filter,
	setFilter,
}: {
	nodes: SnmpNodeRecord[]
	filter: LocationFilter
	setFilter: (f: LocationFilter) => void
}) {
	const raws = useMemo(() => nodes.map((n) => n.location), [nodes])
	const options = useMemo(() => locationOptions(raws, filter), [raws, filter])
	const active = LEVELS.some((l) => filter[l].length)
	return (
		<DropdownMenu>
			<DropdownMenuTrigger asChild>
				<Button
					type="button"
					variant="ghost"
					size="icon"
					className={cn("h-7 w-7 text-muted-foreground", active && "text-sky-600 dark:text-sky-400 bg-sky-500/10")}
					aria-label={t`Filter by location`}
					title={t`Filter by location`}
				>
					<MapPinIcon className="size-4" />
				</Button>
			</DropdownMenuTrigger>
			<DropdownMenuContent align="end" className="max-w-[94vw] max-h-[70vh] overflow-y-auto">
				<div className="grid grid-cols-1 sm:grid-cols-3 divide-y sm:divide-y-0 sm:divide-x">
					{LEVELS.map((level) => (
						<div key={level} className="min-w-44">
							<DropdownMenuLabel className="px-3.5">{levelLabel(level, true)}</DropdownMenuLabel>
							<DropdownMenuSeparator />
							<div className="px-1 pb-1 sm:max-h-80 overflow-y-auto">
								{options[level].map((o) => (
									<DropdownMenuCheckboxItem
										key={o.value}
										checked={filter[level].some((v) => v.toLowerCase() === o.value.toLowerCase())}
										onSelect={(e) => e.preventDefault()}
										onCheckedChange={() => setFilter(toggleLocation(raws, filter, level, o.value))}
									>
										<span className={cn("truncate max-w-56", !o.value && "text-muted-foreground")}>{optionLabel(o.value)}</span>
										<span className="ms-auto ps-3 text-xs text-muted-foreground tabular-nums">{o.count}</span>
									</DropdownMenuCheckboxItem>
								))}
								{options[level].length === 0 && (
									<div className="px-2.5 py-1.5 text-sm text-muted-foreground">
										<Trans>None found</Trans>
									</div>
								)}
							</div>
						</div>
					))}
				</div>
			</DropdownMenuContent>
		</DropdownMenu>
	)
}

/** what is chosen, each with a cross to take it away */
export function LocationChips({
	nodes,
	filter,
	setFilter,
}: {
	nodes: SnmpNodeRecord[]
	filter: LocationFilter
	setFilter: (f: LocationFilter) => void
}) {
	const chosen = LEVELS.flatMap((level) => filter[level].map((value) => ({ level, value })))
	if (chosen.length === 0) return null
	return (
		<div className="mb-3 sm:mb-4 flex flex-wrap items-center gap-2 text-sm">
			<MapPinIcon className="size-4 text-muted-foreground" />
			{chosen.map(({ level, value }) => (
				<button
					key={`${level}:${value}`}
					type="button"
					className="inline-flex items-center gap-1.5 rounded-full border bg-muted/50 py-0.5 ps-2.5 pe-2 hover:bg-muted"
					aria-label={t`Remove ${optionLabel(value)}`}
					onClick={() => setFilter(toggleLocation(nodes.map((n) => n.location), filter, level, value))}
				>
					<span className="text-muted-foreground">{levelLabel(level)}</span>
					{optionLabel(value)}
					<XIcon className="size-3.5 text-muted-foreground" />
				</button>
			))}
			<button
				type="button"
				className="text-xs text-muted-foreground hover:text-foreground underline underline-offset-2"
				onClick={() => setFilter(NO_LOCATION_FILTER)}
			>
				<Trans>Clear</Trans>
			</button>
		</div>
	)
}
