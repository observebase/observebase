import { assetImageUrl } from "@/lib/remote-assets"
import type { ResolvedTheme } from "@/lib/theme"

import { withUniqueKeys } from "../frames"
import { tileUrl, type TileSource } from "./basemaps"
import {
  labelPlacement,
  symbolOffset,
  symbolPath,
  type DrawnLayer,
  type MarkersLayerModel,
} from "./geo-model"
import {
  DayNightLayer,
  GeojsonLayer,
  HeatmapLayer,
  NetworkEdges,
  PhotosLayer,
  RouteLayer,
  type Box,
  type Hovering,
} from "./layers/draw"
import { project, type LonLat, type View } from "./projection"
import { visibleTiles } from "./tiles"

const seamOverlap = 0.5

export function TileLayer({
  source,
  view,
  width,
  height,
  opacity,
  repeat,
}: {
  source: TileSource
  view: View
  width: number
  height: number
  opacity: number
  repeat: boolean
}) {
  const tiles = visibleTiles(view, width, height, {
    minLevel: source.minZoom,
    maxLevel: source.maxZoom,
    repeat,
  })
  return (
    <g opacity={opacity} aria-hidden="true">
      {tiles.map((tile) => {
        const href = assetImageUrl(tileUrl(source, tile))
        if (href === null) return null
        return (
          <image
            key={`${tile.z}/${tile.column}/${tile.y}`}
            href={href}
            x={tile.left}
            y={tile.top}
            width={tile.size + seamOverlap}
            height={tile.size + seamOverlap}
            preserveAspectRatio="none"
          />
        )
      })}
    </g>
  )
}

function MarkersLayer({
  layer,
  box,
  hovering,
}: {
  layer: MarkersLayerModel
  box: Box
  hovering: Hovering
}) {
  const { left, top, size, width, height } = box
  const { onHover, onLeave } = hovering
  const hoverable = hovering.hoverable && layer.tooltip
  return (
    <g>
      {layer.markers.flatMap((marker) => {
        const x = left + marker.x * size
        const y = top + marker.y * size
        const symbol = symbolOffset(layer.symbolAlign, marker.radius)
        const { dx, dy, anchor, baseline } = labelPlacement(
          layer.label,
          marker.radius,
          layer.textSize
        )
        const reach =
          2 * marker.radius +
          layer.textSize * 2 +
          Math.max(Math.abs(layer.label.offsetX), Math.abs(layer.label.offsetY))
        if (x < -reach || x > width + reach) return []
        if (y < -reach || y > height + reach) return []
        return [
          <g key={marker.key}>
            <path
              d={symbolPath(marker.symbol, marker.radius)}
              transform={`translate(${x + symbol.dx} ${y + symbol.dy}) rotate(${marker.rotation})`}
              onPointerEnter={hoverable ? (e) => onHover(marker, e) : undefined}
              onPointerMove={hoverable ? (e) => onHover(marker, e) : undefined}
              onPointerLeave={hoverable ? onLeave : undefined}
              style={{
                fill: marker.color,
                fillOpacity: layer.fillOpacity * layer.opacity,
                stroke: "var(--background)",
                strokeWidth: layer.outlineWidth,
                strokeOpacity: layer.opacity,
              }}
            />
            {marker.text === null ? null : (
              <text
                x={x + dx}
                y={y + dy}
                textAnchor={anchor}
                dominantBaseline={baseline}
                fontSize={layer.textSize}
                pointerEvents="none"
                style={{
                  fill: "var(--foreground)",
                  stroke: "var(--background)",
                  strokeWidth: 3,
                  paintOrder: "stroke",
                  opacity: layer.opacity,
                }}
              >
                {marker.text}
              </text>
            )}
          </g>,
        ]
      })}
    </g>
  )
}

function MapLayer({
  layer,
  view,
  box,
  theme,
  repeat,
  hovering,
}: {
  layer: DrawnLayer
  view: View
  box: Box
  theme: ResolvedTheme
  repeat: boolean
  hovering: Hovering
}) {
  switch (layer.kind) {
    case "tiles":
      return (
        <TileLayer
          source={layer.source}
          view={view}
          width={box.width}
          height={box.height}
          opacity={layer.opacity}
          repeat={repeat}
        />
      )
    case "markers":
      return <MarkersLayer layer={layer} box={box} hovering={hovering} />
    case "heatmap":
      return <HeatmapLayer layer={layer} box={box} theme={theme} />
    case "geojson":
      return <GeojsonLayer layer={layer} box={box} {...hovering} />
    case "dayNight":
      return <DayNightLayer layer={layer} box={box} />
    case "route":
      return <RouteLayer layer={layer} box={box} {...hovering} />
    case "photos":
      return <PhotosLayer layer={layer} box={box} {...hovering} />
    case "network":
      return <NetworkEdges layer={layer} box={box} />
  }
}

export function MapLayers({
  layers,
  ...drawing
}: {
  layers: readonly DrawnLayer[]
  view: View
  box: Box
  theme: ResolvedTheme
  repeat: boolean
  hovering: Hovering
}) {
  return withUniqueKeys(layers, (layer) => `${layer.kind}:${layer.name}`).map(
    ({ key, item }) => <MapLayer key={key} layer={item} {...drawing} />
  )
}

export function MeasuredRoute({
  route,
  box: { left, top, size },
}: {
  route: readonly LonLat[]
  box: Box
}) {
  if (route.length === 0) return null
  const points = withUniqueKeys(route, ({ lon, lat }) => `${lon},${lat}`).map(
    ({ key, item }) => {
      const { x, y } = project(item.lon, item.lat)
      return { key, x: left + x * size, y: top + y * size }
    }
  )
  return (
    <g pointerEvents="none">
      {points.length > 1 ? (
        <polyline
          points={points.map(({ x, y }) => `${x},${y}`).join(" ")}
          fill="none"
          style={{ stroke: "var(--foreground)", strokeWidth: 2 }}
        />
      ) : null}
      {points.map(({ key, x, y }) => (
        <circle
          key={key}
          cx={x}
          cy={y}
          r={4}
          style={{
            fill: "var(--background)",
            stroke: "var(--foreground)",
            strokeWidth: 2,
          }}
        />
      ))}
    </g>
  )
}
