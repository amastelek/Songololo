import { atom } from "nanostores"

/** how fast the sensor ticker moves, in pixels per second; the Nodes ticker follows at 80% */
export const $sensorTickerSpeed = atom(0)
