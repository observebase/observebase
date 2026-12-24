import { cn } from "@/lib/utils"

const citeChipClass =
  "inline-flex h-4 min-w-4 items-center justify-center rounded-chip bg-primary-container px-1 font-mono text-11 leading-4 font-semibold text-on-primary-container"

const citeButtonClass = cn(
  citeChipClass,
  "outline-none hover:bg-primary hover:text-primary-foreground focus-visible:ring-2 focus-visible:ring-ring aria-pressed:bg-primary aria-pressed:text-primary-foreground"
)

export { citeButtonClass, citeChipClass }
