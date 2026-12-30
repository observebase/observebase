import { RadioIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

const pulsingRing =
  "relative border-primary text-primary hover:text-primary after:pointer-events-none after:absolute after:-inset-px after:rounded-[inherit] after:ring-3 after:ring-primary/40 motion-safe:after:animate-pulse"

export function LiveTailButton({
  on,
  blocked,
  describedBy,
  onToggle,
}: {
  on: boolean
  blocked: string | undefined
  describedBy?: string | undefined
  onToggle: () => void
}) {
  return (
    <Button
      type="button"
      variant="outline"
      aria-pressed={on}
      disabled={blocked !== undefined}
      focusableWhenDisabled
      title={blocked}
      aria-describedby={describedBy}
      className={cn(
        "aria-disabled:pointer-events-auto aria-disabled:cursor-not-allowed narrow:h-11",
        on && pulsingRing
      )}
      onClick={onToggle}
    >
      <RadioIcon aria-hidden="true" />
      <span className="@max-[900px]/top:sr-only">
        {on ? "Stop live tail" : "Live tail"}
      </span>
    </Button>
  )
}
