import { atom } from "nanostores"

/** how fast the sensor ticker moves, in pixels per second; 0 when there is none */
export const $sensorTickerSpeed = atom(0)

const DEFAULT_SPEED = 90
/** each ticker goes at 80% of the one above it: sensors, nodes, RAG INFRA */
const STEP = 0.8
export const nodesSpeed = (sensors: number) => (sensors || DEFAULT_SPEED) * STEP
export const infraSpeed = (sensors: number) => nodesSpeed(sensors) * STEP
