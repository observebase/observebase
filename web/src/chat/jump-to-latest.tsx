import { ArrowDownIcon } from "lucide-react"

import { Button } from "@/components/ui/button"

export function JumpToLatest({
  shown,
  onJump,
}: {
  shown: boolean
  onJump: () => void
}) {
  if (!shown) return null
  return (
    <div className="pointer-events-none absolute inset-x-0 bottom-full flex justify-center pb-2">
      <Button
        type="button"
        variant="outline"
        size="icon"
        aria-label="Jump to the latest message"
        title="Jump to the latest message"
        className="pointer-events-auto rounded-full"
        onClick={onJump}
      >
        <ArrowDownIcon aria-hidden="true" />
      </Button>
    </div>
  )
}
