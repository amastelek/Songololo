import { useId } from "react"


export function Logo({ className }: { className?: string }) {
	const id = useId()

	return (
		<svg role="img" aria-label="Songololo" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 360 75" className={className}>
			<defs>
				<linearGradient id={id} x1="0%" y1="20%" x2="100%" y2="120%">
					<stop offset="10%" style={{ stopColor: "#747bff" }} />
					<stop offset="90%" style={{ stopColor: "#24eb5c" }} />
				</linearGradient>
			</defs>
			<text
				x="0"
				y="62"
				textLength="356"
				lengthAdjust="spacingAndGlyphs"
				fontSize="78"
				fontWeight="700"
				fontFamily="Righteous, ui-rounded, 'Arial Rounded MT Bold', system-ui, sans-serif"
				letterSpacing="-2"
				className="duration-250 group-hover:opacity-0 group-hover:ease-in ease-out"
			>
				songololo
			</text>
			<text
				x="0"
				y="62"
				textLength="356"
				lengthAdjust="spacingAndGlyphs"
				fontSize="78"
				fontWeight="700"
				fontFamily="Righteous, ui-rounded, 'Arial Rounded MT Bold', system-ui, sans-serif"
				letterSpacing="-2"
				className="opacity-0 duration-250 group-hover:opacity-100 ease-in-out"
				fill={`url(#${id})`}
			>
				songololo
			</text>
		</svg>
	)
}
