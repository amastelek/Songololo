import { atom } from "nanostores"
import { pb } from "@/lib/api"

/** Hub-wide feature switches (fork addition). Off stops the work behind a table. */
export type FeatureName = "snmp" | "lldp" | "nodes" | "energy" | "cooling" | "modbus" | "bacnet" | "mqtt" | "iot" | "speedtest" | "sensoralerts"

interface FeatureState {
	features: Record<FeatureName, boolean>
	canEdit: boolean
}

export const $features = atom<FeatureState | null>(null)

let loading: Promise<void> | null = null

export function loadFeatures() {
	if (!loading) {
		loading = pb
			.send<FeatureState>("/api/beszel/features", {})
			.then((st) => $features.set(st))
			.catch(() => {
				loading = null
			})
	}
	return loading
}

export async function setFeature(name: FeatureName, on: boolean) {
	const st = await pb.send<FeatureState>("/api/beszel/features", { method: "PUT", body: { [name]: on } })
	$features.set(st)
}
