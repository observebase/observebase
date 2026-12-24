import { useId, useRef, type RefObject } from "react"
import type { QueryKey } from "@tanstack/react-query"

import { useActivityStacked } from "@/activity/activity-store"
import { editWidth } from "@/components/dock/card-width"
import type { Selections } from "@/api/keys"
import { DockHeader } from "@/components/dock/dock-header"
import { DockPanel } from "@/components/dock/dock-panel"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import type { PanelDataResponse } from "@/dashboards/queries"
import { useSetDashboardSearch, type InspectTab } from "@/dashboards/search"
import type { PreparedFrame } from "@/panels/transforms/names"
import type { DataPanel, Variable } from "@/spec"

import { DataTab } from "./data-tab"
import { QueryTab } from "./query-tab"
import { useRequestTiming } from "./request-timing"
import { StatsTab } from "./stats-tab"

export type InspectTarget = {
  panel: DataPanel
  title: string
  data: PanelDataResponse | undefined
  frames: PreparedFrame[] | undefined
  queryKey: QueryKey
  selections: Selections
  body: RefObject<HTMLElement | null>
  refetch: () => void
}

export const inspectPaneId = "inspect-pane"

export function wantsWideInspect(panel: { type: string }): boolean {
  return panel.type === "table" || panel.type === "logs"
}

type Props = {
  title: string
  tab: InspectTab
  target: InspectTarget | null
  variables: readonly Variable[]
  zone: string | undefined
  onClose: () => void
  onTabChange?: (tab: InspectTab) => void
  inContainer?: boolean
  wide?: boolean
}

export function InspectPane({
  title,
  tab,
  target,
  variables,
  zone,
  onClose,
  onTabChange,
  inContainer = false,
  wide = false,
}: Props) {
  const headingId = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const stacked = useActivityStacked(wide)
  const setSearch = useSetDashboardSearch()
  const timing = useRequestTiming(target?.queryKey)
  const changeTab =
    onTabChange ??
    ((value: InspectTab) =>
      setSearch((state) => ({ ...state, inspectTab: value }), {
        replace: true,
      }))
  return (
    <DockPanel
      panelKey="inspect"
      id={inspectPaneId}
      labelledBy={headingId}
      size={
        wide
          ? { kind: "inspect-wide", name: "Inspect", bounds: editWidth }
          : { kind: "inspect", name: "Inspect" }
      }
      stacked={inContainer ? "container" : stacked}
    >
      <DockHeader
        headingId={headingId}
        headingRef={heading}
        title="Inspect"
        description={title}
        onClose={onClose}
        closeLabel="Close panel"
      />
      <Tabs
        value={tab}
        onValueChange={changeTab}
        className="min-h-0 flex-1 gap-0"
      >
        <div className="flex-none border-b px-4 py-2.5">
          <TabsList activateOnFocus aria-label="Inspect">
            <TabsTrigger value="data">Data</TabsTrigger>
            <TabsTrigger value="query">Query</TabsTrigger>
            <TabsTrigger value="stats">Stats</TabsTrigger>
          </TabsList>
        </div>
        <TabsContent value="data" className="min-h-0 overflow-auto p-4">
          <DataTab target={target} title={title} zone={zone} />
        </TabsContent>
        <TabsContent value="query" className="min-h-0 overflow-auto p-4">
          <QueryTab target={target} variables={variables} zone={zone} />
        </TabsContent>
        <TabsContent value="stats" className="min-h-0 overflow-auto p-4">
          <StatsTab target={target} timing={timing} zone={zone} />
        </TabsContent>
      </Tabs>
    </DockPanel>
  )
}
