import { Trans, useLingui } from "@lingui/react/macro"
import { memo, useEffect } from "react"
import { FeatureGate } from "@/components/feature-switch"
import { FieldDevices } from "@/components/field/field-devices"
import { FooterRepoLink } from "@/components/footer-repo-link"

/** BACnet/IP cooling controllers found by agent scans (fork addition) */
export default memo(() => {
	const { t } = useLingui()
	useEffect(() => {
		document.title = `${t`Cooling`} / Songololo`
	}, [t])
	return (
		<>
			<FeatureGate name="cooling" title={<Trans>Cooling</Trans>}>
				<FieldDevices protocol="bacnet" />
			</FeatureGate>
			<FooterRepoLink />
		</>
	)
})
