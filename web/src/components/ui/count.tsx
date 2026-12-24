import { countText } from "@/lib/text"
import { cn } from "@/lib/utils"

const base =
  "inline-flex shrink-0 items-center justify-center rounded-full border border-transparent font-semibold whitespace-nowrap tabular-nums"

const placeClasses = {
  inline:
    "ml-1.5 h-[18px] min-w-[18px] px-[5px] align-middle text-11 leading-4",
  corner:
    "-ml-2.5 h-4 min-w-4 -translate-y-2 px-1 text-10 leading-[14px] ring-2 ring-background",
} as const

const toneClasses = {
  neutral: "bg-muted text-muted-foreground",
  unread: "bg-primary text-primary-foreground",
} as const

type Props = {
  value: number
  place?: keyof typeof placeClasses
  tone?: keyof typeof toneClasses
  selected?: boolean
  more?: boolean
  cap?: number
  className?: string
}

export function Count({
  value,
  place = "inline",
  tone = "neutral",
  selected = false,
  more = false,
  cap,
  className,
}: Props) {
  if (value <= 0 && tone === "unread") return null
  return (
    <span
      data-slot="count"
      data-tone={tone}
      data-place={place}
      className={cn(
        base,
        placeClasses[place],
        toneClasses[tone],
        selected && tone === "neutral" && "border-border bg-background",
        className
      )}
    >
      {countText(value, { cap, more })}
    </span>
  )
}
