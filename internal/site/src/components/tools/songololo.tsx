import type { CSSProperties } from "react"
import { cn } from "@/lib/utils"

/**
 * A songololo that crawls to and fro in the room that is left on a line, while a tool runs (fork
 * addition). Now and then it stops and arches its back. The walking is all CSS (index.css), so it
 * takes nothing from a performance test.
 */

const SEGMENTS = 12
const STEP = 7
const WIDTH = SEGMENTS * STEP + 20
const HEIGHT = 34
const BODY = 21 // the middle of the body when it walks

export function Songololo({ color = "#3fbf5f", className, asleep }: { color?: string; className?: string; /** it stays where it is */ asleep?: boolean }) {
	return (
		<div className={cn("songololo-path min-w-28 flex-1 overflow-hidden", asleep && "songololo-asleep", className)} style={{ height: HEIGHT }} aria-hidden>
			<svg viewBox={`0 0 ${WIDTH} ${HEIGHT}`} width={WIDTH} height={HEIGHT} className="songololo" style={{ color }}>
				{Array.from({ length: SEGMENTS }, (_, i) => {
					const head = i === SEGMENTS - 1
					const x = 7 + i * STEP
					const thick = Math.min(5.4, 3.6 + i * 0.4)
					// how far along the body: the middle goes up the most, and the ends come together
					const along = i / (SEGMENTS - 1)
					const arch = { "--up": `${(-11 * Math.sin(Math.PI * along)).toFixed(1)}px`, "--in": `${((0.5 - along) * 20).toFixed(1)}px` } as CSSProperties
					// the steps and the wave go through the body from the tail to the head
					const late = (seconds: number) => ({ animationDelay: `${(-seconds * (SEGMENTS - i)).toFixed(2)}s` })
					return (
						<g key={i} className="songololo-arch" style={arch}>
							<g className="songololo-body" style={late(0.09)}>
								{!head &&
									[0, 1].map((side) => {
										const at = x + (side ? 2 : -1)
										return (
											<path
												key={side}
												d={`M${at} ${BODY + 2}l${side ? 0.8 : -0.8} 9.5`}
												className={cn("songololo-leg", side === 1 && "songololo-leg-other")}
												style={{ ...late(0.11), transformOrigin: `${at}px ${BODY + 2}px` }}
											/>
										)
									})}
								{head &&
									[0, 1].map((side) => (
										<path
											key={side}
											d={side ? `M${x + 3} ${BODY - 3}q5 -4 10 -2` : `M${x + 1} ${BODY - 5}q3 -8 8 -8`}
											className={cn("songololo-feeler", side === 1 && "songololo-feeler-other")}
											style={{ transformOrigin: side ? `${x + 3}px ${BODY - 3}px` : `${x + 1}px ${BODY - 5}px` }}
										/>
									))}
								<ellipse cx={x} cy={BODY} rx={head ? 6 : 4.6} ry={head ? 6 : thick} fill="currentColor" />
								{!head && i % 2 === 0 && <ellipse cx={x} cy={BODY} rx={4.6} ry={thick} className="fill-black/20" />}
								{head && (
									<>
										<circle cx={x + 2.1} cy={BODY - 1.6} r={1.8} fill="#fff" />
										<circle cx={x + 2.7} cy={BODY - 1.6} r={0.9} fill="#111" />
									</>
								)}
							</g>
						</g>
					)
				})}
			</svg>
		</div>
	)
}
