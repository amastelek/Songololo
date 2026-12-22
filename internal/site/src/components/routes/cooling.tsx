import { useLingui } from "@lingui/react/macro"
import { memo, useEffect } from "react"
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
			<FieldDevices protocol="bacnet" />
			<FooterRepoLink />
		</>
	)
})
