import { useEffect, useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { PlusIcon } from "lucide-react"

import { useServerOffers } from "@/api/me"
import { PageHeader } from "@/components/page-header"
import { Button, buttonVariants } from "@/components/ui/button"
import { docsPageUrl } from "@/lib/docs"
import { defaultPageSize } from "@/lib/paging"
import { cn } from "@/lib/utils"

import { AccessRequestsSection } from "./access-requests"
import { mcpSourcesPageQuery } from "./mcp-sources/queries"
import { McpSourcesSection } from "./mcp-sources/sources-table"
import type { DatasourceType } from "./draft"
import { DatasourcePanel, type ConfirmLeave } from "./datasource-panel"
import { DatasourceTable } from "./datasource-table"
import type { DatasourcesSearch } from "./datasources-search"
import { datasourcePageQuery } from "./queries"

type Target =
  { mode: "create"; type?: DatasourceType } | { mode: "edit"; uid: string }

function panelKey(target: Target): string {
  return target.mode === "edit" ? `edit:${target.uid}` : "create"
}

type Props = { search: DatasourcesSearch; focusMcpSources?: boolean }

export function DatasourcesPage({ search, focusMcpSources = false }: Props) {
  const offersMcpSources = useServerOffers().mcp_sources
  const [target, setTarget] = useState<Target | null>(null)
  const [addingMcp, setAddingMcp] = useState(false)
  const [granted, setGranted] = useState(0)
  const trigger = useRef<HTMLElement | null>(null)
  const confirmLeave: ConfirmLeave = useRef(null)
  const mcpHeading = useRef<HTMLHeadingElement>(null)

  const datasourcesPending = useQuery(
    datasourcePageQuery(search.page ?? 1, search.page_size ?? defaultPageSize)
  ).isPending
  const mcpPending = useQuery({
    ...mcpSourcesPageQuery(1, defaultPageSize),
    enabled: offersMcpSources,
  }).isPending
  const settled = !datasourcesPending && !mcpPending

  useEffect(() => {
    if (!focusMcpSources || !settled) return
    const frame = requestAnimationFrame(() => {
      mcpHeading.current?.scrollIntoView({ block: "start" })
      mcpHeading.current?.focus({ preventScroll: true })
    })
    return () => cancelAnimationFrame(frame)
  }, [focusMcpSources, settled])

  function leavePanel(action: () => void) {
    if (confirmLeave.current === null) action()
    else confirmLeave.current(action)
  }

  function open(next: Target, from: HTMLElement) {
    if (target !== null && panelKey(next) === panelKey(target)) return
    leavePanel(() => {
      trigger.current = from
      setTarget(next)
    })
  }

  function pickMcp(from?: HTMLElement) {
    leavePanel(() => {
      if (from !== undefined) trigger.current = from
      setTarget(null)
      setAddingMcp(true)
    })
  }

  function pickNative(type: DatasourceType) {
    leavePanel(() => {
      setAddingMcp(false)
      setTarget({ mode: "create", type })
    })
  }

  return (
    <>
      <PageHeader
        title={focusMcpSources ? "MCP sources" : "Datasources"}
        actions={
          <div className="flex flex-wrap gap-2">
            <a
              href={docsPageUrl("connect/datasources-in-the-app")}
              target="_blank"
              rel="noopener noreferrer"
              className={cn(
                buttonVariants({ variant: "outline" }),
                "font-normal"
              )}
            >
              How datasources work
              <span className="sr-only"> (opens in a new tab)</span>
            </a>
            <Button
              onClick={(event) => open({ mode: "create" }, event.currentTarget)}
            >
              <PlusIcon aria-hidden="true" />
              Add source
            </Button>
          </div>
        }
      />
      <AccessRequestsSection
        onGranted={(uid) => {
          if (target?.mode === "edit" && target.uid === uid) {
            setGranted((count) => count + 1)
          }
        }}
      />
      <section aria-labelledby="datasources-heading">
        <h2 id="datasources-heading" className="sr-only">
          Datasources
        </h2>
        <DatasourceTable
          search={search}
          onAdd={(from) => open({ mode: "create" }, from)}
          onEdit={(uid, from) => open({ mode: "edit", uid }, from)}
        />
      </section>
      {offersMcpSources ? (
        <div className={cn("mt-10", focusMcpSources && "min-h-dvh")}>
          <McpSourcesSection
            headingRef={mcpHeading}
            adding={addingMcp}
            addTrigger={trigger}
            onAdd={pickMcp}
            onAddClose={() => setAddingMcp(false)}
            onPickNative={pickNative}
          />
        </div>
      ) : null}
      {target === null ? null : (
        <DatasourcePanel
          key={`${panelKey(target)}:${granted}`}
          target={target}
          trigger={trigger}
          onClose={() => setTarget(null)}
          onPickMcp={() => pickMcp()}
          confirmLeave={confirmLeave}
        />
      )}
    </>
  )
}
