import { Trans, useLingui } from "@lingui/react/macro"
import { memo, useEffect } from "react"
import { EnvironmentSensors } from "@/components/cooling/environment-sensors"
import { FeatureGate } from "@/components/feature-switch"
import { FieldDevices } from "@/components/field/field-devices"
import { FooterRepoLink } from "@/components/footer-repo-link"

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
					<FieldDevices protocol="bacnet" />
					<EnvironmentSensors />
				</div>
			</FeatureGate>
			<FooterRepoLink />
		</>
	)
})
