import type { CSSProperties } from "react"
import { useSearch } from "@tanstack/react-router"
import { PanelLeftIcon } from "lucide-react"

import {
  useActivityStacked,
  useActivityStore,
  useDashboardPanelWidth,
} from "@/activity/activity-store"
import { Skeleton } from "@/components/ui/skeleton"
import { cn } from "@/lib/utils"

import { gridMargin } from "./fit-layout"
import { gridRowHeight } from "./stack-heights"

type WithCustomProperties = CSSProperties & Record<`--${string}`, string>

function activityWidth(width: number): WithCustomProperties {
  return { "--activity-w": `${width}px` }
}

export function pageClass(stacked: boolean) {
  return cn(
    "flex overflow-x-clip bg-background text-foreground narrow:overflow-x-visible",
    stacked
      ? "min-h-svh flex-wrap"
      : "h-svh flex-nowrap narrow:h-auto narrow:min-h-svh"
  )
}

const skeletonPanels = [
  { place: "large", span: "min-[800px]:col-span-12 row-span-8" },
  { place: "small left", span: "min-[800px]:col-span-6 row-span-4" },
  { place: "small right", span: "min-[800px]:col-span-6 row-span-4" },
  { place: "full width", span: "min-[800px]:col-span-24 row-span-8" },
]

export function DashboardPageSkeleton() {
  const open = useActivityStore((state) => state.open)
  const stacked = useActivityStacked(false)
  const width = useDashboardPanelWidth()
  const { kiosk } = useSearch({ strict: false })
  return (
    <div className="flex min-h-svh bg-chrome" aria-busy="true">
      {kiosk ? null : (
        <PanelLeftIcon
          aria-hidden="true"
          className="absolute top-[17px] left-[18px] size-4 text-muted-foreground narrow:hidden"
          strokeWidth={1.8}
        />
      )}
      <div className={cn(pageClass(open && stacked), "min-w-0 flex-1")}>
        <div className="@container/dash flex min-h-0 min-w-0 flex-[1_1_560px] flex-col">
          <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 pt-3 pr-2.5 pb-2.5 pl-[52px] narrow:flex-nowrap narrow:pl-4">
            <Skeleton className="h-[26px] w-64 flex-[0_1_22rem] animate-none motion-safe:animate-pulse" />
            <Skeleton className="h-8 w-[575px] max-w-full animate-none motion-safe:animate-pulse narrow:w-24" />
          </div>
          <main className="min-h-0 flex-1 overflow-auto pt-1 pr-2.5 pb-2.5 pl-4">
            <div
              className="grid grid-cols-1 min-[800px]:grid-cols-24"
              style={{ gridAutoRows: gridRowHeight, gap: gridMargin }}
            >
              {skeletonPanels.map(({ place, span }) => (
                <Skeleton
                  key={place}
                  className={`${span} animate-none motion-safe:animate-pulse`}
                />
              ))}
            </div>
          </main>
        </div>
        {open ? (
          <div
            aria-hidden="true"
            style={activityWidth(width)}
            className={cn(
              "bg-background narrow:fixed narrow:inset-x-0 narrow:bottom-0 narrow:z-40 narrow:h-[85svh] narrow:w-auto narrow:rounded-t-card narrow:border-t narrow:border-l-0",
              stacked
                ? "h-[70svh] w-full flex-none border-t"
                : "max-h-full max-w-full flex-[0_0_var(--activity-w)] border-l"
            )}
          />
        ) : null}
      </div>
    </div>
  )
}
