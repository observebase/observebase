import { useLayoutEffect, useMemo, useRef, type CSSProperties } from "react"
import { ArrowDownIcon, ArrowUpIcon, CircleIcon, MinusIcon } from "lucide-react"

import { anchorProps, NewTabMark } from "@/dashboards/dashboard-links"
import { useTheme } from "@/lib/theme"
import { cn } from "@/lib/utils"

import { rectWithin, surfaceOf, useAnchorPublisher } from "../anchor-layout"
import {
  useStableActionRunner,
  type StableActionRunner,
} from "../actions/action-runner"
import type { LinkScope, ResolvedLink } from "../field-config"
import { itemInteraction } from "../actions/item-interaction"
import { LinksMenu } from "../actions/links-menu"
import { resolveColor } from "../colors"
import { thresholdIcons } from "../thresholds"
import type { PanelRenderer } from "../types"
import type { ValueAnchorLayout } from "../value-anchors"
import { cssColorToRgb, readableText } from "../contrast"
import { Sparkline } from "./sparkline"
import { sparklineHasArea, sparklinePoints } from "./sparkline-points"
import {
  fittedValueSize,
  isWideTile,
  rowMinHeight,
  sparklineHeightFor,
  tileGap,
  tilesAcross,
  tileSize,
  valueBaseSize,
} from "./stat-grid"
import {
  changeTone,
  statScope,
  statTiles,
  type ChangeDirection,
  type ChangeTone,
  statDisplay,
  type StatTile,
} from "./stat-tiles"

const valueClass =
  "min-w-0 truncate text-[28px] font-semibold tracking-[-0.02em] tabular-nums"

const changeIcons: Record<ChangeDirection, typeof ArrowUpIcon> = {
  up: ArrowUpIcon,
  down: ArrowDownIcon,
  flat: MinusIcon,
}

const changeColors: Record<Exclude<ChangeTone, "value" | "none">, string> = {
  ok: "var(--threshold-ok)",
  critical: "var(--threshold-critical)",
}

function gridFor(
  orientation: string,
  across: number,
  rowMin: number
): CSSProperties {
  const rows = `minmax(${rowMin}px, 1fr)`
  switch (orientation) {
    case "horizontal":
      return {
        gridAutoFlow: "column",
        gridAutoColumns: "minmax(120px, 1fr)",
        gridTemplateRows: rows,
      }
    case "vertical":
      return {
        gridTemplateColumns: "minmax(0, 1fr)",
        gridAutoRows: rows,
      }
    default:
      return {
        gridTemplateColumns: `repeat(${across}, minmax(0, 1fr))`,
        gridAutoRows: rows,
      }
  }
}

type SparkLine = ReturnType<typeof sparklinePoints>

type TileLook = {
  display: ReturnType<typeof statDisplay>
  size: ReturnType<typeof tileSize>
  showName: boolean
  showText: boolean
  sideBySide: boolean
}

function tileParts(
  { textMode }: TileLook["display"],
  wide: boolean,
  tileCount: number
): Pick<TileLook, "showName" | "showText" | "sideBySide"> {
  const showText = textMode !== "none"
  const showName =
    textMode === "valueAndName" || (textMode === undefined && tileCount > 1)
  return { showName, showText, sideBySide: wide && showName && showText }
}

function rowsOf(orientation: string, tileCount: number, across: number) {
  switch (orientation) {
    case "horizontal":
      return 1
    case "vertical":
      return tileCount
    default:
      return Math.ceil(tileCount / across)
  }
}

function valueStyle(
  text: string,
  unit: string,
  { display, size, sideBySide }: TileLook
): CSSProperties | undefined {
  if (display.valueSize) return { fontSize: display.valueSize }
  if (sideBySide) return undefined
  const room = size.width - 24 - (unit ? unit.length * 8 + 6 : 0)
  const fitted = fittedValueSize(text, room, size.height)
  return fitted === valueBaseSize ? undefined : { fontSize: fitted }
}

function TileName({
  name,
  filled,
  look: { display, sideBySide },
}: {
  name: string
  filled: boolean
  look: TileLook
}) {
  const centered = display.justify === "center"
  return (
    <span
      title={name}
      style={display.titleSize ? { fontSize: display.titleSize } : undefined}
      className={cn(
        "shrink-0 truncate text-13 font-medium",
        sideBySide ? "min-w-0 shrink" : "px-3",
        centered && !sideBySide && "text-center",
        !filled && "text-muted-foreground"
      )}
    >
      {name}
    </span>
  )
}

function changeColor(
  tone: ChangeTone,
  valueColor: string | null
): string | undefined {
  if (tone === "none") return undefined
  return tone === "value" ? (valueColor ?? undefined) : changeColors[tone]
}

function TileChange({
  change,
  color,
  filled,
  display,
}: {
  change: NonNullable<StatTile["change"]>
  color: string | null
  filled: boolean
  display: TileLook["display"]
}) {
  const ChangeIcon = changeIcons[change.direction]
  const tone = changeTone(
    change.direction,
    display.percentChangeColor ?? "standard"
  )
  return (
    <span
      data-stat-change=""
      data-direction={change.direction}
      style={
        display.percentSize ? { fontSize: display.percentSize } : undefined
      }
      className={cn(
        "flex shrink-0 items-center gap-0.5 text-13",
        !filled && "text-muted-foreground"
      )}
    >
      <ChangeIcon
        className="size-[13px]"
        strokeWidth={2.4}
        aria-hidden="true"
        style={{ color: filled ? undefined : changeColor(tone, color) }}
      />
      <span className="sr-only">{change.word} </span>
      {change.text}
    </span>
  )
}

function TileValue({
  tile,
  link,
  filled,
  look,
}: {
  tile: StatTile
  link: ResolvedLink | undefined
  filled: boolean
  look: TileLook
}) {
  const { display, sideBySide } = look
  const nameAsValue = display.textMode === "name"
  const primary = nameAsValue ? tile.name : tile.amount
  const unit = nameAsValue ? "" : tile.unit
  const style = valueStyle(primary, unit, look)
  return (
    <div
      className={cn(
        "flex shrink-0 items-baseline gap-1.5 leading-none",
        !sideBySide && "px-3",
        display.justify === "center" && !sideBySide && "justify-center"
      )}
    >
      {link ? (
        <a
          {...anchorProps(link)}
          data-stat-value=""
          title={link.title}
          aria-label={`${primary}${unit ? ` ${unit}` : ""}: ${link.title}${link.newTab ? " (opens in new tab)" : ""}`}
          style={style}
          className={cn(
            valueClass,
            "-mx-1 rounded-sm px-1 underline-offset-4 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-inset"
          )}
        >
          {primary}
          {link.newTab ? <NewTabMark /> : null}
        </a>
      ) : (
        <span data-stat-value="" style={style} className={valueClass}>
          {primary}
        </span>
      )}
      {unit ? (
        <span
          data-stat-unit=""
          className={cn("shrink-0 text-13", !filled && "text-muted-foreground")}
        >
          {unit}
        </span>
      ) : null}
      {display.percentChange && tile.change ? (
        <TileChange
          change={tile.change}
          color={tile.color}
          filled={filled}
          display={display}
        />
      ) : null}
    </div>
  )
}

function TileHeading({
  tile,
  link,
  filled,
  look,
}: {
  tile: StatTile
  link: ResolvedLink | undefined
  filled: boolean
  look: TileLook
}) {
  const { display, showName, showText, sideBySide } = look
  return (
    <div
      className={cn(
        "flex shrink-0 flex-col",
        sideBySide && "flex-row items-baseline justify-between gap-3 px-3",
        sideBySide && display.justify === "center" && "justify-center"
      )}
    >
      {showName ? (
        <TileName name={tile.name} filled={filled} look={look} />
      ) : null}
      {showText ? (
        <TileValue tile={tile} link={link} filled={filled} look={look} />
      ) : null}
    </div>
  )
}

function TileThreshold({
  threshold,
  color,
  filled,
  centered,
}: {
  threshold: StatTile["threshold"]
  color: string | null
  filled: boolean
  centered: boolean
}) {
  if (threshold.level === "base" && !color) return null
  const Icon =
    threshold.level === "base" ? CircleIcon : thresholdIcons[threshold.level]
  return (
    <span
      className={cn(
        "flex shrink-0 items-center gap-1.5 px-3 text-xs",
        centered && "justify-center",
        !filled && "text-muted-foreground"
      )}
    >
      <Icon
        className="size-[13px]"
        strokeWidth={2.4}
        fill={threshold.level === "base" ? "currentColor" : "none"}
        aria-hidden="true"
        data-stat-icon=""
        style={{ color: color ?? undefined }}
      />
      {threshold.label}
    </span>
  )
}

function TileGraph({
  line,
  color,
  filled,
  look: { display, size },
}: {
  line: SparkLine
  color: string | null
  filled: boolean
  look: TileLook
}) {
  return (
    <div
      className="mt-auto min-h-0 shrink"
      style={{ height: sparklineHeightFor(size.height) }}
    >
      <Sparkline
        line={line}
        stroke={filled ? "currentColor" : (color ?? "var(--series-1)")}
        strokeOpacity={filled ? 0.5 : 1}
        area={sparklineHasArea(filled, display.graphStyle)}
      />
    </div>
  )
}

function tileLabel(label: string, { text, threshold }: StatTile): string {
  const level = threshold.level === "base" ? "" : `, ${threshold.label}`
  return `${label}: ${text}${level}`
}

function StatTileView({
  tile,
  label,
  line,
  filledText,
  look,
  links,
  runner,
}: {
  tile: StatTile
  label: string
  line: SparkLine
  filledText: string | undefined
  look: TileLook
  links: LinkScope
  runner: StableActionRunner
}) {
  const { display, showText } = look
  const filled = display.colorMode === "background" && tile.color !== null
  const drawn = line.length > 0
  const {
    links: dataLinks,
    actions,
    oneClick,
    run,
  } = itemInteraction(tile, statScope(tile, links), runner, showText)
  const menuLinks = showText ? dataLinks.slice(1) : dataLinks
  const thresholdColor = display.colorMode === "value" ? tile.color : null
  return (
    <div
      role="group"
      aria-label={tileLabel(label, tile)}
      data-stat-tile=""
      {...oneClick}
      data-color-mode={display.colorMode}
      data-graph={String(drawn)}
      data-threshold={tile.threshold.level}
      className={cn(
        "relative flex min-h-0 flex-col overflow-hidden rounded-md text-foreground data-one-click:cursor-pointer",
        filled && "pt-2"
      )}
      style={
        filled
          ? {
              backgroundColor: tile.color ?? undefined,
              color: filledText,
            }
          : undefined
      }
    >
      <TileHeading
        tile={tile}
        link={dataLinks[0]}
        filled={filled}
        look={look}
      />
      {showText ? (
        <TileThreshold
          threshold={tile.threshold}
          color={thresholdColor}
          filled={filled}
          centered={display.justify === "center"}
        />
      ) : null}
      {drawn ? (
        <TileGraph
          line={line}
          color={thresholdColor}
          filled={filled}
          look={look}
        />
      ) : null}
      {menuLinks.length > 0 || actions.length > 0 ? (
        <LinksMenu
          links={menuLinks}
          actions={actions}
          reason={runner.reason}
          onAction={run}
          subject={tile.name}
          className="absolute top-1 right-1 text-current"
          linkIcon
        />
      ) : null}
    </div>
  )
}

const StatPanel: PanelRenderer = ({
  panel,
  frames,
  fields,
  display: rawDisplay,
  zone,
  meta,
  width,
  height,
  links,
}) => {
  const { resolved: theme } = useTheme()
  const { runner, dialog } = useStableActionRunner(panel.id, meta)
  const display = useMemo(() => statDisplay(rawDisplay), [rawDisplay])
  const tiles = useMemo(
    () => statTiles(frames, fields, display, panel.unit, zone),
    [frames, fields, display, panel.unit, zone]
  )
  const background = display.colorMode === "background"
  const anyFilled = background && tiles.some((tile) => tile.color !== null)
  const across = tilesAcross(
    display.orientation,
    width,
    anyFilled ? height - tileGap : height,
    tiles.length
  )
  const columns = Math.ceil(width / across)
  const size = tileSize(width, height, across, tiles.length)
  const wide = isWideTile(display.wideLayout, size)
  const rowMin = rowMinHeight(
    height,
    rowsOf(display.orientation, tiles.length, across)
  )
  const lines = useMemo(
    () =>
      tiles.map((tile) =>
        display.graph && tile.points.length >= 2
          ? sparklinePoints(tile.points, columns)
          : []
      ),
    [tiles, display.graph, columns]
  )
  const filledText = useMemo(
    () =>
      tiles.map((tile) => {
        if (display.colorMode !== "background" || !tile.color) return undefined
        const rgb = cssColorToRgb(resolveColor(tile.color))
        return rgb ? readableText(rgb) : undefined
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps -- resolveColor reads the live theme tokens; panel-stat.spec "recomputes the text color when the theme flips" fails without theme here
    [tiles, display.colorMode, theme]
  )
  const gridRef = useRef<HTMLDivElement>(null)
  const publish = useAnchorPublisher("stat")
  useLayoutEffect(() => {
    const grid = gridRef.current
    if (grid === null) return
    const measure = () =>
      publish(statAnchorLayout(grid, tiles, { width, height }))
    measure()
    grid.addEventListener("scroll", measure, { passive: true })
    return () => grid.removeEventListener("scroll", measure)
  }, [publish, tiles, width, height])
  const look: TileLook = {
    display,
    size,
    ...tileParts(display, wide, tiles.length),
  }

  return (
    <>
      <div
        ref={gridRef}
        className={cn("grid gap-2 overflow-auto", anyFilled && "p-2 pt-0")}
        style={{
          width,
          height,
          ...gridFor(display.orientation, across, rowMin),
        }}
      >
        {tiles.map((tile, index) => (
          <StatTileView
            key={tile.key}
            tile={tile}
            label={tiles.length > 1 ? tile.name : panel.title}
            line={lines[index] ?? []}
            filledText={filledText[index]}
            look={look}
            links={links}
            runner={runner}
          />
        ))}
      </div>
      {dialog}
    </>
  )
}

function statAnchorLayout(
  grid: HTMLElement,
  tiles: readonly StatTile[],
  body: { width: number; height: number }
): ValueAnchorLayout {
  const root = surfaceOf(grid)
  const drawn = grid.querySelectorAll(":scope > [data-stat-tile]")
  return {
    body,
    targets: tiles.flatMap((tile, index) => {
      const element = drawn[index]
      if (element === undefined) return []
      return [
        {
          rect: rectWithin(element, root),
          name: tile.name,
          labels: tile.labels,
          text: tile.text,
        },
      ]
    }),
  }
}

export default StatPanel
