import { RadioIcon } from "lucide-react"

import { Button } from "@/components/ui/button"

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
      className="narrow:h-11"
      onClick={onToggle}
    >
      <RadioIcon aria-hidden="true" />
      <span className="@max-[900px]/top:sr-only">
        {on ? "Stop live tail" : "Live tail"}
      </span>
    </Button>
  )
}
