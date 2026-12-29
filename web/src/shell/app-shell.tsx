import { useEffect, useState } from "react"
import { Outlet, useRouteContext } from "@tanstack/react-router"

import { narrowQuery } from "@/lib/use-narrow"
import { TraceHost } from "@/chat/run-panel/trace-host"
import { edition } from "@/edition"
import { InboxPanel } from "@/inbox/inbox-panel"
import { isModChord } from "@/lib/shortcuts"
import { cn } from "@/lib/utils"

import { AuditorBar } from "./auditor-bar"
import { CommandPalette } from "./command-palette"
import { HideCrumbContext } from "./crumbs"
import { PhoneBar } from "./phone-bar"
import { PhoneHeaderHostContext } from "./phone-header"
import { Sidebar } from "./sidebar"
import { PanelHostContext } from "./side-panel"
import { sidebarChordKey, sidebarShortcut } from "./sidebar-shortcut"
import { useSidebarStore } from "./sidebar-store"
import { TopRow } from "./top-row"
import { ActionsHostContext } from "./top-row-actions"
import { LeadHostContext } from "./top-row-lead"
import { TitleHostContext } from "./top-row-title"
import { useSidebarFolded } from "./use-folded"

function useSidebarShortcut() {
  const forced = useSidebarFolded()
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (!isModChord(event, sidebarChordKey)) return
      event.preventDefault()
      const { collapsed, sheetOpen, setCollapsed, setSheetOpen } =
        useSidebarStore.getState()
      const action = sidebarShortcut({
        phone: window.matchMedia(narrowQuery).matches,
        forced,
        collapsed,
        sheetOpen,
      })
      if (action === "collapse") setCollapsed(true)
      else if (action === "expand") setCollapsed(false)
      else if (action === "open-sheet") setSheetOpen(true)
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [forced])
  useEffect(() => {
    if (!forced) useSidebarStore.getState().setSheetOpen(false)
  }, [forced])
}

export function AppShell() {
  useSidebarShortcut()
  const { principal } = useRouteContext({ from: "/_authed" })
  const auditor = principal.role === "auditor"
  const [panelHost, setPanelHost] = useState<HTMLDivElement | null>(null)
  const [actionsHost, setActionsHost] = useState<HTMLDivElement | null>(null)
  const [titleHost, setTitleHost] = useState<HTMLSpanElement | null>(null)
  const [leadHost, setLeadHost] = useState<HTMLSpanElement | null>(null)
  const [phoneHost, setPhoneHost] = useState<HTMLDivElement | null>(null)
  const [crumbHidden, setCrumbHidden] = useState(false)
  return (
    <PanelHostContext value={panelHost}>
      <TraceHost>
        <ActionsHostContext value={actionsHost}>
          <TitleHostContext value={titleHost}>
            <LeadHostContext value={leadHost}>
              <PhoneHeaderHostContext value={phoneHost}>
                <HideCrumbContext value={setCrumbHidden}>
                  <div
                    className={cn(
                      "flex h-svh bg-chrome text-foreground",
                      auditor && "flex-col"
                    )}
                  >
                    {auditor ? <AuditorBar /> : <Sidebar />}
                    <div className="group/shell @container flex min-w-0 flex-1 flex-wrap overflow-x-hidden overflow-y-auto bg-background">
                      <main
                        id="main"
                        className="flex max-h-full min-h-0 min-w-0 flex-[1_1_560px] flex-col overflow-hidden @max-[1000px]:group-has-[aside[data-drops]]/shell:max-h-none"
                      >
                        <div ref={setPhoneHost} className="contents" />
                        {auditor ? null : <PhoneBar />}
                        <TopRow
                          setActionsHost={setActionsHost}
                          setTitleHost={setTitleHost}
                          setLeadHost={setLeadHost}
                          crumbHidden={crumbHidden}
                          inbox={!auditor}
                        />
                        {edition.Notice ? <edition.Notice /> : null}
                        <div className="relative min-h-0 flex-1 overflow-auto px-6 pt-3.5 pb-7 narrow:px-4">
                          <Outlet />
                        </div>
                      </main>
                      <div ref={setPanelHost} className="contents" />
                      {auditor ? null : <InboxPanel />}
                    </div>
                    {auditor ? null : <CommandPalette />}
                  </div>
                </HideCrumbContext>
              </PhoneHeaderHostContext>
            </LeadHostContext>
          </TitleHostContext>
        </ActionsHostContext>
      </TraceHost>
    </PanelHostContext>
  )
}
