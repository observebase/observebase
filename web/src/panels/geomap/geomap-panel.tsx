import {
  useCallback,
  useId,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
} from "react"

import { useTheme } from "@/lib/theme"

import type { PanelRenderer } from "../types"
import { basemapOf, type Basemap } from "./basemaps"
import {
  BlockedTilesNote,
  DebugLine,
  MeasureReadout,
  MeasureToggle,
  ScaleBars,
  ZoomControls,
} from "./controls"
import {
  fitChoice,
  fitPoints,
  initialView,
  skippedText,
  truncatedText,
  viewOptions,
  viewTuning,
  type GeoModel,
  type Tip,
} from "./geo-model"
import { LayerLegend } from "./layer-legend"
import { BlockedGeojsonNote } from "./layers/draw"
import { MapLayers, MeasuredRoute, TileLayer } from "./map-layers"
import { MapTooltip, type Hover } from "./map-tooltip"
import { unproject, zoomBounds, type LonLat, type View } from "./projection"
import { pathMeters } from "./scale"
import { useGeoModel } from "./use-geo-model"
import { useMapGestures, useMeasure } from "./use-map-gestures"
import { useMapTiles } from "./use-map-tiles"
import { useMapView } from "./use-map-view"

const keyboardHint =
  "Arrow keys pan, plus and minus zoom, 0 resets the view. View as table lists every marker."

function notesOf(model: GeoModel, basemap: Basemap): string[] {
  return [
    ...model.notes,
    basemap.kind === "unusable" ? basemap.reason : null,
    model.skipped > 0 ? skippedText(model.skipped) : null,
    model.truncated > 0 ? truncatedText(model.truncated) : null,
  ].filter((note) => note !== null)
}

function MapFooter({
  display,
  notes,
  blockedTiles,
  blockedGeojson,
  attributions,
  zoom,
  centre,
}: {
  display: Record<string, unknown>
  notes: readonly string[]
  blockedTiles: string | null
  blockedGeojson: readonly string[]
  attributions: readonly string[]
  zoom: number
  centre: LonLat
}) {
  return (
    <div className="pointer-events-none absolute inset-x-0 bottom-0 flex justify-between gap-3 px-2 pb-1 text-xs text-muted-foreground">
      <span className="min-w-0 truncate">
        {notes.join(" ")}
        {blockedTiles !== null ? (
          <>
            {notes.length > 0 ? " " : null}
            <BlockedTilesNote host={blockedTiles} />
          </>
        ) : null}
        {blockedGeojson.map((host) => (
          <span key={host}>
            {" "}
            <BlockedGeojsonNote host={host} />
          </span>
        ))}
      </span>
      <span className="flex shrink-0 gap-3">
        {display.showDebug === true ? (
          <DebugLine zoom={zoom} latitude={centre.lat} longitude={centre.lon} />
        ) : null}
        {display.showAttribution === false ? null : (
          <span>{attributions.join(" · ")}</span>
        )}
      </span>
    </div>
  )
}

function MapControls({
  display,
  view,
  bounds,
  moved,
  measuring,
  onZoom,
  onReset,
  onMeasure,
}: {
  display: Record<string, unknown>
  view: View
  bounds: ReturnType<typeof zoomBounds>
  moved: boolean
  measuring: boolean
  onZoom: (step: number) => void
  onReset: () => void
  onMeasure: () => void
}) {
  return (
    <div className="absolute top-2 left-2 flex flex-col gap-1">
      {display.showZoom === false ? null : (
        <ZoomControls
          canZoomIn={view.zoom < bounds.highest}
          canZoomOut={view.zoom > bounds.lowest}
          canReset={moved}
          onZoomIn={() => onZoom(1)}
          onZoomOut={() => onZoom(-1)}
          onReset={onReset}
        />
      )}
      {display.showMeasure === true ? (
        <MeasureToggle active={measuring} onToggle={onMeasure} />
      ) : null}
    </div>
  )
}

const GeomapPanel: PanelRenderer = (props) => {
  const { display, width, height, stateScope } = props
  const { resolved: theme } = useTheme()
  const model = useGeoModel(props, theme)
  const basemap = useMemo(() => basemapOf(display, theme), [display, theme])
  const options = useMemo(() => viewOptions(display), [display])
  const tuning = useMemo(() => viewTuning(display), [display])
  const points = useMemo(
    () => fitPoints(model, fitChoice(display)),
    [model, display]
  )
  const initial = useMemo(
    () => initialView(options, points, width, height, tuning),
    [options, points, width, height, tuning]
  )
  const tiles = useMapTiles(basemap, model.layers)
  const [hover, setHover] = useState<Hover | null>(null)
  const hideHover = useCallback(() => setHover(null), [])
  const frame = useRef<HTMLDivElement>(null)
  const [surface, setSurface] = useState<SVGSVGElement | null>(null)
  const map = useMapView({
    surface,
    initial,
    width,
    height,
    limits: tuning.limits,
    wheelZoom: display.mouseWheelZoom === true,
    stateScope,
    shared: display.sharedView === true,
    onMove: hideHover,
  })
  const measure = useMeasure()
  const gestures = useMapGestures(map, measure, hideHover)
  const hintId = useId()

  if (model.reason) {
    return (
      <div
        className="flex items-center justify-center p-4 text-center text-sm text-muted-foreground"
        style={{ width, height }}
      >
        {model.reason}
      </div>
    )
  }

  const { view, box } = map
  const centre = unproject(view.center.x, view.center.y)
  const repeatWorld = display.noRepeat !== true
  const legends = model.layers.flatMap((layer) =>
    layer.kind === "markers" && layer.legend ? [layer.legend] : []
  )

  function showHover(tip: Tip, event: ReactPointerEvent<SVGElement>) {
    if (gestures.isDragging() || !frame.current) return
    const bounds = frame.current.getBoundingClientRect()
    setHover({
      tip,
      x: event.clientX - bounds.left,
      y: event.clientY - bounds.top,
    })
  }

  return (
    <div
      ref={frame}
      data-markers={model.markers.length}
      data-view={options.mode}
      className="relative overflow-hidden"
      style={{ width, height }}
    >
      <svg
        ref={setSurface}
        tabIndex={0}
        role="group"
        aria-roledescription="map"
        aria-label={`Map with ${model.markers.length} markers`}
        aria-describedby={hintId}
        width={width}
        height={height}
        className={`block touch-none focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring ${
          measure.active
            ? "cursor-crosshair"
            : "cursor-grab active:cursor-grabbing"
        }`}
        {...gestures.handlers}
      >
        {tiles.basemapTiles ? (
          <TileLayer
            source={tiles.basemapTiles}
            view={view}
            width={width}
            height={height}
            opacity={
              typeof display.basemapOpacity === "number"
                ? display.basemapOpacity
                : 1
            }
            repeat={repeatWorld}
          />
        ) : null}
        {tiles.outline === null ? null : (
          <path
            d={tiles.outline}
            transform={`translate(${box.left} ${box.top}) scale(${box.size})`}
            vectorEffect="non-scaling-stroke"
            style={{ fill: "none", stroke: "var(--border)", strokeWidth: 1 }}
          />
        )}
        <MapLayers
          layers={tiles.allowedLayers}
          view={view}
          box={box}
          theme={theme}
          repeat={repeatWorld}
          hovering={{
            hoverable: display.tooltip !== "none",
            onHover: showHover,
            onLeave: hideHover,
          }}
        />
        <MeasuredRoute route={measure.route} box={box} />
      </svg>
      <MapControls
        display={display}
        view={view}
        bounds={zoomBounds(width, height, tuning.limits)}
        moved={map.moved}
        measuring={measure.active}
        onZoom={map.zoomBy}
        onReset={map.reset}
        onMeasure={measure.toggle}
      />
      {measure.active ? (
        <MeasureReadout
          points={measure.route.length}
          meters={pathMeters(measure.route)}
        />
      ) : null}
      {display.showScale === true ? (
        <ScaleBars latitude={centre.lat} zoom={view.zoom} />
      ) : null}
      {legends.length > 0 ? <LayerLegend legends={legends} /> : null}
      <span id={hintId} className="sr-only">
        {keyboardHint}
      </span>
      <MapFooter
        display={display}
        notes={notesOf(model, basemap)}
        blockedTiles={tiles.blockedHost}
        blockedGeojson={model.blocked}
        attributions={tiles.attributions}
        zoom={view.zoom}
        centre={centre}
      />
      {hover ? (
        <MapTooltip hover={hover} width={width} height={height} />
      ) : null}
    </div>
  )
}

export default GeomapPanel
