import uPlot from "uplot"

import { resolveColor } from "@/panels/colors"

import { markerSpans, selectedRangeId, type MarkerSpan } from "./markers"
import type { Annotation } from "./queries"

export type PlotPlace = {
  left: number
  top: number
  width: number
  height: number
  fromMs: number
  toMs: number
}

const bandOpacity = 0.1

export function annotationMarkersPlugin(
  annotations: () => readonly Annotation[],
  onPlace: (place: PlotPlace | null) => void
): uPlot.Plugin {
  return {
    hooks: {
      draw: (u) => {
        const { min, max } = u.scales.x ?? {}
        if (min == null || max == null) return
        const fromMs = min * 1000
        const toMs = max * 1000
        const { left, top, width, height } = u.bbox
        const ratio = uPlot.pxRatio
        const spans = markerSpans(annotations(), { fromMs, toMs, width })
        if (spans.length > 0) {
          const { ctx } = u
          const line = (x: number) => {
            const at = Math.round(left + x) + 0.5
            ctx.moveTo(at, top)
            ctx.lineTo(at, top + height)
          }
          const paint = (group: readonly MarkerSpan[], token: string) => {
            if (group.length === 0) return
            const color = resolveColor(token)
            ctx.fillStyle = color
            ctx.globalAlpha = bandOpacity
            for (const { x, x2 } of group) {
              if (x2 !== null) ctx.fillRect(left + x, top, x2 - x, height)
            }
            ctx.globalAlpha = 1
            ctx.strokeStyle = color
            ctx.lineWidth = Math.max(1, Math.round(ratio))
            ctx.beginPath()
            for (const { x, x2 } of group) {
              line(x)
              if (x2 !== null) line(x2)
            }
            ctx.stroke()
          }
          const selected = (span: MarkerSpan) =>
            span.annotation.id === selectedRangeId
          ctx.save()
          ctx.beginPath()
          ctx.rect(left, top, width, height)
          ctx.clip()
          paint(
            spans.filter((span) => !selected(span)),
            "var(--threshold-info)"
          )
          paint(spans.filter(selected), "var(--selection-strong)")
          ctx.restore()
        }
        onPlace({
          left: left / ratio,
          top: top / ratio,
          width: width / ratio,
          height: height / ratio,
          fromMs,
          toMs,
        })
      },
      destroy: () => onPlace(null),
    },
  }
}
