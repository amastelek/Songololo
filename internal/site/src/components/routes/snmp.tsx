import { useLingui } from "@lingui/react/macro"
import { lazy, memo, Suspense, useEffect, useState } from "react"
import { FooterRepoLink } from "@/components/footer-repo-link"
import { NoCredentialList } from "@/components/nodes/no-credential"
import SnmpTable from "@/components/snmp-table/snmp-table"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"

const SnmpDevicesList = lazy(() => import("@/components/snmp-table/devices-list"))

/** All SNMP nodes across agents, and the device (poll target) list */
export default memo(() => {
	const { t } = useLingui()
	const [tab, setTab] = useState("nodes")

	useEffect(() => {
		document.title = `${t`SNMP Nodes`} / Songololo`
	}, [t])

	return (
		<>
			<Tabs value={tab} onValueChange={setTab} className="grid gap-4">
				<TabsList className="w-fit">
					<TabsTrigger value="nodes">{t`Devices polled`}</TabsTrigger>
					<TabsTrigger value="devices">{t`Devices`}</TabsTrigger>
				</TabsList>
				<TabsContent value="nodes" className="mt-0">
					<SnmpTable />
					<NoCredentialList />
				</TabsContent>
				<TabsContent value="devices" className="mt-0">
					<Suspense>{tab === "devices" && <SnmpDevicesList />}</Suspense>
				</TabsContent>
			</Tabs>
			<FooterRepoLink />
		</>
	)
})
