import { MaximizeIcon, ZoomInIcon, ZoomOutIcon } from "lucide-react"

import { Button } from "@/components/ui/button"

export function ZoomToolbar({
  canZoomIn,
  canZoomOut,
  onZoomIn,
  onZoomOut,
  onReset,
}: {
  canZoomIn: boolean
  canZoomOut: boolean
  onZoomIn: () => void
  onZoomOut: () => void
  onReset: () => void
}) {
  return (
    <div
      role="toolbar"
      aria-label="Zoom"
      className="absolute top-2 left-2 flex gap-1"
    >
      <Button
        size="icon-xs"
        aria-label="Zoom in"
        disabled={!canZoomIn}
        onClick={onZoomIn}
      >
        <ZoomInIcon />
      </Button>
      <Button
        size="icon-xs"
        aria-label="Zoom out"
        disabled={!canZoomOut}
        onClick={onZoomOut}
      >
        <ZoomOutIcon />
      </Button>
      <Button size="icon-xs" aria-label="Reset zoom" onClick={onReset}>
        <MaximizeIcon />
      </Button>
    </div>
  )
}
