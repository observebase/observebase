import type { ReactNode } from "react"

import { cn } from "@/lib/utils"
import { CommandPalette } from "@/shell/command-palette"
import { PhoneBar } from "@/shell/phone-bar"
import { Sidebar } from "@/shell/sidebar"

import { pageClass } from "./dashboard-page-skeleton"

export function DashboardFrame({
  title,
  kiosk,
  stacked,
  children,
}: {
  title: string
  kiosk: boolean
  stacked: boolean
  children: ReactNode
}) {
  return (
    <div className="flex min-h-svh bg-chrome">
      {kiosk ? null : <Sidebar alwaysCollapsed />}
      <div className="flex min-w-0 flex-1 flex-col">
        {kiosk ? null : (
          <>
            <PhoneBar title={title} />
            <CommandPalette />
          </>
        )}
        <div
          className={cn(
            pageClass(stacked),
            "@container min-w-0 @max-[1000px]:has-[[data-panel-host]>aside]:h-auto @max-[1000px]:has-[[data-panel-host]>aside]:min-h-svh @max-[1000px]:has-[[data-panel-host]>aside]:flex-wrap narrow:flex-1"
          )}
        >
          {children}
        </div>
      </div>
    </div>
  )
}
