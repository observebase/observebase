import { Mark } from "@/components/brand/mark"
import { cn } from "@/lib/utils"

type Props = { size?: number; className?: string }

const markToFontSize = 1.05

export function Wordmark({ size = 14, className }: Props) {
  const px = Math.max(12, size)
  return (
    <span
      translate="no"
      className={cn(
        "inline-flex items-center gap-[0.36em] font-sans leading-none font-semibold tracking-[-0.035em] whitespace-nowrap text-foreground",
        className
      )}
      style={{ fontSize: px }}
    >
      <Mark size={Math.round(px * markToFontSize)} />
      Observebase
    </span>
  )
}
