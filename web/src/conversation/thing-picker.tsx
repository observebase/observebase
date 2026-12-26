import { useEffect } from "react"
import {
  ChartLineIcon,
  DatabaseIcon,
  LayoutDashboardIcon,
  SearchIcon,
  TargetIcon,
  type LucideIcon,
} from "lucide-react"

import type { ThingKind } from "./tokens"
import type { useThingPicker } from "./use-thing-picker"

const kindIcons: Record<ThingKind, LucideIcon> = {
  service: TargetIcon,
  dashboard: LayoutDashboardIcon,
  panel: ChartLineIcon,
  datasource: DatabaseIcon,
  saved_search: SearchIcon,
}

function heading(query: string): string {
  return query === ""
    ? "Name a dashboard, an observation or another thing"
    : `Matching "${query}"`
}

export function ThingPicker({
  picker,
}: {
  picker: ReturnType<typeof useThingPicker>
}) {
  const { activeIndex, optionId, things } = picker

  useEffect(() => {
    if (activeIndex < 0) return
    document
      .getElementById(optionId(activeIndex))
      ?.scrollIntoView({ block: "nearest" })
  }, [activeIndex, optionId])

  return (
    <div className="absolute bottom-[calc(100%+6px)] left-0 z-20 flex w-[min(360px,100%)] flex-col overflow-hidden rounded-card border border-border bg-popover p-1">
      <p
        aria-hidden="true"
        className="px-2 pt-1.5 pb-1 text-11 font-medium text-muted-foreground"
      >
        {heading(picker.query)}
      </p>
      <ul
        id={picker.listboxId}
        role="listbox"
        aria-label="Insert a token"
        className="max-h-[272px] overflow-y-auto"
      >
        {things.map((thing, index) => {
          const Icon = kindIcons[thing.kind]
          return (
            <li
              key={`${thing.kind}:${thing.id}`}
              id={optionId(index)}
              role="option"
              aria-selected={index === activeIndex}
              className="flex h-[34px] cursor-pointer items-center gap-2.5 rounded-control px-2 text-13 aria-selected:bg-muted"
              onMouseDown={(event) => event.preventDefault()}
              onMouseMove={() => picker.setActive(index)}
              onClick={() => picker.insert(index)}
            >
              <Icon
                aria-hidden="true"
                className="size-3.5 flex-none text-muted-foreground"
              />
              <span className="min-w-0 flex-1 truncate">{thing.name}</span>
              <span className="flex-none text-xs text-muted-foreground">
                {thing.detail}
              </span>
            </li>
          )
        })}
      </ul>
      {things.length === 0 ? (
        <p className="px-2 py-2 text-13 text-muted-foreground">
          {picker.loading ? "Searching..." : "Nothing matches."}
        </p>
      ) : null}
    </div>
  )
}
