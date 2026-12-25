import { useLingui } from "@lingui/react/macro"
import { useStore } from "@nanostores/react"
import { useMemo, useState } from "react"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { $allSystemsById } from "@/lib/stores"

/** the agent a network tool runs on: the chosen one, else the first that is up */
export function useAgent() {
	const systems = useStore($allSystemsById)
	const agents = useMemo(() => Object.values(systems).sort((a, b) => a.name.localeCompare(b.name)), [systems])
	const [chosen, setChosen] = useState("")
	return { agents, systems, system: chosen || (agents.find((a) => a.status === "up") ?? agents[0])?.id || "", setChosen }
}

export function AgentSelect({ agents, system, setChosen }: Pick<ReturnType<typeof useAgent>, "agents" | "system" | "setChosen">) {
	const { t } = useLingui()
	return (
		<Select value={system} onValueChange={setChosen}>
			<SelectTrigger className="h-9 w-48" aria-label={t`Agent`}>
				<SelectValue placeholder={t`Agent`} />
			</SelectTrigger>
			<SelectContent>
				{agents.map((a) => (
					<SelectItem key={a.id} value={a.id} disabled={a.status !== "up"}>
						{a.name}
					</SelectItem>
				))}
			</SelectContent>
		</Select>
	)
}
