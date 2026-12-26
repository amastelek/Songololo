import { t } from "@lingui/core/macro"
import { useEffect, useState } from "react"
import { formatRelativeTime } from "@/lib/utils"

/** How long ago a device was polled, counting on while it is looked at (fork addition). */
export function PolledAgo({ polled }: { polled?: number }) {
	const [now, setNow] = useState(() => Date.now())
	useEffect(() => {
		const i = setInterval(() => setNow(Date.now()), 1000)
		return () => clearInterval(i)
	}, [])
	if (!polled) return <>{t`Not polled yet`}</>
	// the agent's clock can be a little ahead of this computer's
	return <>{t`Polled ${formatRelativeTime(Math.max(0, Math.floor((now - polled) / 1000)))}`}</>
}
