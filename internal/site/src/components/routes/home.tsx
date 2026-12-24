import { useLingui } from "@lingui/react/macro"
import { memo, Suspense, useEffect, useMemo } from "react"
import SystemsTable from "@/components/systems-table/systems-table"
import { LandingWidgets } from "@/components/home/landing-widgets"
import { SensorTicker } from "@/components/home/sensor-ticker"
import { FooterRepoLink } from "@/components/footer-repo-link"

export default memo(() => {
	const { t } = useLingui()

	useEffect(() => {
		document.title = `${t`All Systems`} / Songololo`
	}, [t])

	return useMemo(
		() => (
			<>
				<LandingWidgets />
				<SensorTicker />
				<Suspense>
					<SystemsTable />
				</Suspense>
				<FooterRepoLink />
			</>
		),
		[]
	)
})
