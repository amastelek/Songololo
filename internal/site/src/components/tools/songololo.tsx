import { cn } from "@/lib/utils"

/**
 * A songololo that crawls to and fro in the room that is left on a line, while a tool runs (fork
 * addition). The walking is all CSS (index.css), so it takes nothing from a performance test.
 */

const SEGMENTS = 11
const STEP = 6

export function Songololo({ color = "#3fbf5f", className }: { color?: string; className?: string }) {
	const width = SEGMENTS * STEP + 18
	return (
		<div className={cn("songololo-path h-6 min-w-20 flex-1 overflow-hidden", className)} aria-hidden>
			<svg viewBox={`0 0 ${width} 24`} width={width} height={24} className="songololo" style={{ color }}>
				{Array.from({ length: SEGMENTS }, (_, i) => {
					const head = i === SEGMENTS - 1
					const x = 6 + i * STEP
					// the wave goes through the body from the tail to the head
					const late = { animationDelay: `${(-0.09 * (SEGMENTS - i)).toFixed(2)}s` }
					return (
						<g key={i} className="songololo-body" style={late}>
							{!head && (
								<>
									<path d={`M${x} 14l-1 7`} className="songololo-leg" style={{ ...late, transformOrigin: `${x}px 14px` }} />
									<path d={`M${x + 2.5} 14l1 7`} className="songololo-leg songololo-leg-other" style={{ ...late, transformOrigin: `${x + 2.5}px 14px` }} />
								</>
							)}
							{head && (
								<>
									<path d={`M${x + 2} 8q3 -5 6 -5`} className="songololo-feeler" style={{ transformOrigin: `${x + 2}px 8px` }} />
									<path d={`M${x + 3} 9q4 -3 7 -2`} className="songololo-feeler" style={{ transformOrigin: `${x + 3}px 9px` }} />
								</>
							)}
							<ellipse cx={x} cy={12} rx={head ? 5.2 : 4} ry={head ? 5.2 : Math.min(4.8, 3.4 + i * 0.35)} fill="currentColor" />
							{!head && i % 2 === 0 && <ellipse cx={x} cy={12} rx={4} ry={Math.min(4.8, 3.4 + i * 0.35)} className="fill-black/20" />}
							{head && (
								<>
									<circle cx={x + 1.8} cy={10.6} r={1.5} fill="#fff" />
									<circle cx={x + 2.3} cy={10.6} r={0.75} fill="#111" />
								</>
							)}
						</g>
					)
				})}
			</svg>
		</div>
	)
}
