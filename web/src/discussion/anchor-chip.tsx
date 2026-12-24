import { PinIcon } from "lucide-react"

import type { Anchor } from "@/comments/thread-queries"
import { useNow } from "@/components/relative-time"

import { anchorTime } from "./anchor-time"

export function AnchorChip({
  title,
  anchor,
  zone,
  onShow,
}: {
  title: string
  anchor: Anchor | null
  zone: string | undefined
  onShow: () => void
}) {
  const now = useNow()
  const time =
    anchor?.from === undefined ? "" : anchorTime(anchor.from, zone, now)
  return (
    <button
      type="button"
      aria-label={`Show ${title}`}
      onClick={onShow}
      className="inline-flex items-center gap-[5px] self-start rounded-chip text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
    >
      <PinIcon aria-hidden="true" className="size-3" />
      {time === "" ? title : `${title} · ${time}`}
    </button>
  )
}
