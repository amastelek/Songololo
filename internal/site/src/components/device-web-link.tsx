import { useLingui } from "@lingui/react/macro"
import { cn } from "@/lib/utils"

/** A device's address as a link to its web page (fork addition); clicks don't reach the row. */
export function DeviceWebLink({ host, className }: { host: string; className?: string }) {
	const { t } = useLingui()
	if (!host) return null
	const h = host.includes(":") && !host.startsWith("[") ? `[${host}]` : host
	return (
		<a
			href={`http://${h}`}
			target="_blank"
			rel="noopener noreferrer"
			className={cn("hover:underline", className)}
			title={t`Open the device's web page`}
			onClick={(e) => e.stopPropagation()}
		>
			{host}
		</a>
	)
}
