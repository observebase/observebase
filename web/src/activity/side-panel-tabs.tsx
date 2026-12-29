import type { ReactNode, Ref } from "react"
import { XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import type { SidePanelTab } from "@/dashboards/search"

const tabLabels: Record<SidePanelTab, string> = {
  chat: "Chat",
  discussion: "Discussion",
  activity: "Activity",
}

type Props = {
  headingId: string
  headingRef: Ref<HTMLHeadingElement>
  tab: SidePanelTab
  openThreads?: number
  onTabChange: (tab: SidePanelTab) => void
  onClose: () => void
  children: ReactNode
}

export function SidePanelTabs({
  headingId,
  headingRef,
  tab,
  openThreads = 0,
  onTabChange,
  onClose,
  children,
}: Props) {
  return (
    <Tabs
      value={tab}
      onValueChange={(next: SidePanelTab) => onTabChange(next)}
      className="min-h-0 flex-1 gap-0"
    >
      <div
        data-slot="dock-header"
        className="visible flex h-header flex-none items-center justify-between gap-2 pr-3 pl-4 narrow:h-header-phone"
      >
        <h2
          id={headingId}
          ref={headingRef}
          tabIndex={-1}
          className="sr-only outline-none"
        >
          {tabLabels[tab]}
        </h2>
        <TabsList aria-label="Side panel">
          <TabsTrigger value="chat">{tabLabels.chat}</TabsTrigger>
          <TabsTrigger value="discussion">
            {tabLabels.discussion}
            {openThreads > 0 ? (
              <>
                <span aria-hidden="true">
                  <Count value={openThreads} selected={tab === "discussion"} />
                </span>
                <span className="sr-only">{openThreads} open</span>
              </>
            ) : null}
          </TabsTrigger>
          <TabsTrigger value="activity">{tabLabels.activity}</TabsTrigger>
        </TabsList>
        <Button size="icon-sm" aria-label="Close panel" onClick={onClose}>
          <XIcon aria-hidden="true" className="size-[15px]" />
        </Button>
      </div>
      <TabsContent value={tab} className="flex min-h-0 flex-1 flex-col">
        {children}
      </TabsContent>
    </Tabs>
  )
}
