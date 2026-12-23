import { Trans, useLingui } from "@lingui/react/macro"
import { memo, useEffect } from "react"
import { EnvironmentSensors } from "@/components/cooling/environment-sensors"
import { FeatureGate, FeatureSwitch } from "@/components/feature-switch"
import { FieldDevices } from "@/components/field/field-devices"
import { FooterRepoLink } from "@/components/footer-repo-link"
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card"

/** BACnet/IP cooling controllers found by agent scans, plus SNMP environment sensors (fork addition) */
export default memo(() => {
	const { t } = useLingui()
	useEffect(() => {
		document.title = `${t`Cooling`} / Songololo`
	}, [t])
	return (
		<>
			<FeatureGate name="cooling" title={<Trans>Cooling</Trans>}>
				<div className="flex flex-col gap-4">
					<Card className="w-full px-3 py-5 sm:py-6 sm:px-6">
						<CardHeader className="p-0">
							<CardTitle className="mb-2 flex items-center gap-3">
								<Trans>Cooling</Trans>
								<FeatureSwitch name="cooling" />
							</CardTitle>
							<CardDescription>
								<Trans>
									BACnet cooling controllers and SNMP environment sensors (temperature and humidity). Turn off BACnet or
									the whole Cooling page with the sliders.
								</Trans>
							</CardDescription>
						</CardHeader>
					</Card>
					<FieldDevices kind="cooling" />
					<EnvironmentSensors />
				</div>
			</FeatureGate>
			<FooterRepoLink />
		</>
	)
})
