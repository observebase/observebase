import { useEffect } from "react"

import {
  clampCenter,
  clampZoom,
  panBy,
  unproject,
  worldSize,
  zoomAround,
  type LonLat,
  type View,
  type ZoomLimits,
} from "./projection"
import { useManualView } from "./shared-view"

const wheelPixelStep = 0.002
const wheelLineStep = 0.05
const wheelMaxStep = 1

export function useMapView({
  surface,
  initial,
  width,
  height,
  limits,
  wheelZoom,
  stateScope,
  shared,
  onMove,
}: {
  surface: SVGSVGElement | null
  initial: View
  width: number
  height: number
  limits: ZoomLimits | undefined
  wheelZoom: boolean
  stateScope: string
  shared: boolean
  onMove: () => void
}) {
  const [manual, setManual] = useManualView(stateScope, shared)
  const view = manual ?? initial
  const size = worldSize(view.zoom)

  useEffect(() => {
    if (!surface || !wheelZoom) return
    const onWheel = (event: WheelEvent) => {
      const step = event.deltaMode === 1 ? wheelLineStep : wheelPixelStep
      const delta = Math.max(
        -wheelMaxStep,
        Math.min(wheelMaxStep, -event.deltaY * step)
      )
      const box = surface.getBoundingClientRect()
      const next = zoomAround(
        view,
        view.zoom + delta,
        event.clientX - box.left,
        event.clientY - box.top,
        width,
        height,
        limits
      )
      if (next.zoom === view.zoom) return
      event.preventDefault()
      onMove()
      setManual(next)
    }
    surface.addEventListener("wheel", onWheel, { passive: false })
    return () => surface.removeEventListener("wheel", onWheel)
  }, [surface, wheelZoom, view, width, height, limits, setManual, onMove])

  function show(next: View | null) {
    onMove()
    setManual(next)
  }

  function pointAt(clientX: number, clientY: number): LonLat {
    const box = surface?.getBoundingClientRect()
    const x = view.center.x + (clientX - (box?.left ?? 0) - width / 2) / size
    const y = view.center.y + (clientY - (box?.top ?? 0) - height / 2) / size
    return unproject(clampCenter(x), clampCenter(y))
  }

  return {
    view,
    moved: manual !== null,
    box: {
      left: width / 2 - view.center.x * size,
      top: height / 2 - view.center.y * size,
      size,
      width,
      height,
    },
    dragTo: setManual,
    zoomBy: (step: number) =>
      show({
        center: view.center,
        zoom: clampZoom(view.zoom + step, width, height, limits),
      }),
    pan: ([x, y]: readonly [number, number]) =>
      show(panBy(view, x, y, width, height)),
    reset: () => show(null),
    pointAt,
  }
}

export type MapView = ReturnType<typeof useMapView>
