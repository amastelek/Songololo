import { CircleHelpIcon, ShuffleIcon } from "lucide-react"
import { useEffect, useState } from "react"
import { pb } from "@/lib/api"
import { cn } from "@/lib/utils"

/**
 * A small icon for a MAC vendor: a file from the hub's vendor-icons folder named after
 * the vendor (ubiquiti.svg) if there is one, else the built-in NeDi icon for its code
 * (ubi.png), else a coloured badge with the vendor's initials.
 */

export function vendorSlug(vendor: string) {
	return vendor
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-+|-+$/g, "")
}

let iconsPromise: Promise<Record<string, string>> | null = null

function loadIcons() {
	iconsPromise ??= pb
		.send<{ icons: Record<string, string> }>("/api/beszel/vendor-icons", {})
		.then((r) => r.icons ?? {})
		.catch(() => ({}))
	return iconsPromise
}

export function useVendorIcons() {
	const [icons, setIcons] = useState<Record<string, string>>({})
	useEffect(() => {
		let live = true
		loadIcons().then((i) => live && setIcons(i))
		return () => {
			live = false
		}
	}, [])
	return icons
}

function hue(s: string) {
	let h = 0
	for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) % 360
	return h
}

function initials(vendor: string) {
	const words = vendor
		.replace(/[^\p{L}\p{N} ]+/gu, " ")
		.split(/\s+/)
		.filter(Boolean)
	if (words.length >= 2) return (words[0][0] + words[1][0]).toUpperCase()
	const w = words[0] ?? "?"
	return (w.length > 3 && w === w.toUpperCase() ? w.slice(0, 3) : w.slice(0, 2)).replace(/^./, (c) => c.toUpperCase())
}

export function VendorIcon({
	vendor,
	code,
	icons,
	className,
}: {
	vendor: string
	/** built-in icon code from the node record */
	code?: string
	icons: Record<string, string>
	className?: string
}) {
	const [broken, setBroken] = useState<string[]>([])
	// the user's folder may also replace a built-in icon by its code (ubi.png)
	const candidates = [icons[vendorSlug(vendor)], code && (icons[code.toLowerCase()] ?? `${code}.png`)].filter(
		(f): f is string => !!f && !broken.includes(f)
	)
	const file = candidates[0]
	const box = cn("size-5 shrink-0 rounded-[5px]", className)
	if (file) {
		return (
			<span
				className="inline-flex shrink-0 items-center h-5 rounded-[4px] bg-white px-0.5 ring-1 ring-black/5"
				title={vendor}
			>
				<img
					src={pb.buildURL(`/api/beszel/vendor-icon/${file}`)}
					alt=""
					className="h-4 w-auto max-w-14 object-contain"
					onError={() => setBroken((b) => [...b, file])}
					loading="lazy"
				/>
			</span>
		)
	}
	if (vendor === "Private (random)") {
		return (
			<span className={cn(box, "grid place-items-center bg-muted text-muted-foreground")} title={vendor}>
				<ShuffleIcon className="size-3" />
			</span>
		)
	}
	if (vendor === "Unknown" || !vendor) {
		return (
			<span className={cn(box, "grid place-items-center bg-muted text-muted-foreground")} title="Unknown">
				<CircleHelpIcon className="size-3" />
			</span>
		)
	}
	const h = hue(vendor)
	return (
		<span
			className={cn(box, "grid place-items-center text-[0.55rem] leading-none font-semibold text-white tracking-tight")}
			style={{ background: `hsl(${h} 55% 42%)` }}
			title={vendor}
			aria-hidden
		>
			{initials(vendor)}
		</span>
	)
}
