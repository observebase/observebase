import {
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type PointerEvent as ReactPointerEvent,
} from "react"

import {
  clampCenter,
  unproject,
  worldSize,
  type LonLat,
  type View,
} from "./projection"
import type { MapView } from "./use-map-view"

const panStep = 0.1
const clickSlop = 4
const panKeys: Record<string, [number, number]> = {
  ArrowLeft: [-panStep, 0],
  ArrowRight: [panStep, 0],
  ArrowUp: [0, -panStep],
  ArrowDown: [0, panStep],
}

type Drag = { startX: number; startY: number; view: View }

export function useMeasure() {
  const [active, setActive] = useState(false)
  const [route, setRoute] = useState<LonLat[]>([])
  function stop() {
    setActive(false)
    setRoute([])
  }
  return {
    active,
    route,
    stop,
    toggle: () => (active ? stop() : setActive(true)),
    add: (point: LonLat) => setRoute((current) => [...current, point]),
  }
}

export function useMapGestures(
  map: MapView,
  measure: ReturnType<typeof useMeasure>,
  onHide: () => void
) {
  const { view } = map
  const drag = useRef<Drag | null>(null)

  function onKeyDown(event: ReactKeyboardEvent<SVGSVGElement>) {
    if (event.altKey || event.ctrlKey || event.metaKey) return
    const pan = panKeys[event.key]
    if (pan) {
      map.pan(pan)
    } else if (event.key === "+" || event.key === "=") map.zoomBy(1)
    else if (event.key === "-") map.zoomBy(-1)
    else if (event.key === "0") map.reset()
    else if (measure.active && event.key === "Enter") {
      measure.add(unproject(view.center.x, view.center.y))
    } else if (measure.active && event.key === "Escape") measure.stop()
    else return
    event.preventDefault()
  }

  function onPointerDown(event: ReactPointerEvent<SVGSVGElement>) {
    drag.current = {
      startX: event.clientX,
      startY: event.clientY,
      view,
    }
    event.currentTarget.setPointerCapture(event.pointerId)
    onHide()
  }

  function onPointerMove(event: ReactPointerEvent<SVGSVGElement>) {
    const active = drag.current
    if (!active) return
    const scale = worldSize(active.view.zoom)
    map.dragTo({
      zoom: active.view.zoom,
      center: {
        x: clampCenter(
          active.view.center.x - (event.clientX - active.startX) / scale
        ),
        y: clampCenter(
          active.view.center.y - (event.clientY - active.startY) / scale
        ),
      },
    })
  }

  function onPointerUp(event: ReactPointerEvent<SVGSVGElement>) {
    const active = drag.current
    drag.current = null
    event.currentTarget.releasePointerCapture(event.pointerId)
    if (!measure.active || !active) return
    const moved = Math.hypot(
      event.clientX - active.startX,
      event.clientY - active.startY
    )
    if (moved >= clickSlop) return
    measure.add(map.pointAt(event.clientX, event.clientY))
  }

  function onPointerCancel(event: ReactPointerEvent<SVGSVGElement>) {
    drag.current = null
    event.currentTarget.releasePointerCapture(event.pointerId)
  }

  return {
    isDragging: () => drag.current !== null,
    handlers: {
      onKeyDown,
      onPointerDown,
      onPointerMove,
      onPointerUp,
      onPointerCancel,
    },
  }
}
