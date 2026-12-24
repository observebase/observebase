import { cn } from "@/lib/utils"

type Props = { size?: number; className?: string }

const gridWidth = 48
const gridHeight = 41

export function Mark({ size = 22, className }: Props) {
  const width = Math.max(16, size)
  return (
    <svg
      width={width}
      height={(width * gridHeight) / gridWidth}
      viewBox={`8 12 ${gridWidth} ${gridHeight}`}
      aria-hidden="true"
      className={cn("block flex-none", className)}
    >
      <rect
        x={8}
        y={12}
        width={20}
        height={9}
        rx={4.5}
        className="fill-mark-upper"
      />
      <rect
        x={32}
        y={12}
        width={11}
        height={9}
        rx={4.5}
        className="fill-mark-upper"
      />
      <circle cx={51.5} cy={16.5} r={4.5} className="fill-mark-base" />
      <rect
        x={8}
        y={27}
        width={30}
        height={9}
        rx={4.5}
        className="fill-mark-middle"
      />
      <rect
        x={42}
        y={27}
        width={14}
        height={9}
        rx={4.5}
        className="fill-mark-middle"
      />
      <rect
        x={8}
        y={42}
        width={48}
        height={11}
        rx={5.5}
        className="fill-mark-base"
      />
    </svg>
  )
}
