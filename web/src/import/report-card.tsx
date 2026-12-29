import { useId, useState } from "react"
import { Link } from "@tanstack/react-router"

import { ButtonPager } from "@/components/button-pager"
import { StatusLabel } from "@/components/status-label"
import { Count } from "@/components/ui/count"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { importedFilter } from "@/health/health-labels"
import { withOccurrenceKeys } from "@/lib/occurrence-keys"
import { isOneOf } from "@/lib/parse"
import { useButtonPaging } from "@/components/use-button-paging"

import { BlockList } from "./block-list"
import {
  filterCounts,
  filterLines,
  initialFilter,
  reportFilters,
  statusLabel,
  type ImportReport,
  type ReportFilter,
} from "./report"

const filterIds = reportFilters.map((item) => item.id)

type Props = {
  report: ImportReport
  imported: boolean
  busy: boolean
}

export function ReportCard({ report, imported, busy }: Props) {
  const [filter, setFilter] = useState<ReportFilter>(() =>
    initialFilter(report)
  )
  const id = useId()
  const [showBlocks, setShowBlocks] = useState(false)
  const hasBlocks = (report.blocks ?? []).length > 0
  const counts = filterCounts(report)
  const paging = useButtonPaging()
  const lines = filterLines(report, filter)
  const shown = lines.slice(
    (paging.page - 1) * paging.pageSize,
    paging.page * paging.pageSize
  )
  const waitsInRepairQueue =
    imported && (report.counts.placeholder > 0 || report.counts.unverified > 0)

  return (
    <section
      aria-labelledby={`${id}-title`}
      aria-busy={busy || undefined}
      className="rounded-card border bg-background"
    >
      <Tabs
        value={filter}
        onValueChange={(next) => {
          if (!isOneOf(filterIds, next)) return
          setFilter(next)
          paging.navigation.onPage(1)
        }}
        className="gap-0"
      >
        <div className="flex flex-wrap items-center justify-between gap-2.5 border-b px-3.5 py-3">
          <h2 id={`${id}-title`} className="text-sm font-semibold">
            Import report
          </h2>
          <TabsList
            activateOnFocus
            aria-label="Filter panels"
            className="max-w-full flex-wrap narrow:h-auto narrow:rounded-card"
          >
            {reportFilters.map((item) => (
              <TabsTrigger
                key={item.id}
                value={item.id}
                className="narrow:min-h-10"
              >
                {item.label}
                <Count value={counts[item.id]} selected />
              </TabsTrigger>
            ))}
          </TabsList>
        </div>
        <TabsContent value={filter}>
          {lines.length === 0 ? (
            <p className="border-b px-3.5 py-3 text-xs text-muted-foreground">
              Nothing in this group.
            </p>
          ) : (
            <ul>
              {shown.map((line) => {
                const label = statusLabel(line.status)
                return (
                  <li
                    key={line.key}
                    className="flex gap-3 border-b px-3.5 py-3"
                  >
                    <span className="w-28 flex-none text-13">
                      <StatusLabel tone={label.tone}>{label.text}</StatusLabel>
                    </span>
                    <span className="flex min-w-0 flex-1 flex-col gap-[3px]">
                      <span className="text-13 font-medium">
                        {line.title}
                        {line.subtitle ? (
                          <span className="ml-1 text-xs font-normal text-muted-foreground">
                            {line.subtitle}
                          </span>
                        ) : null}
                      </span>
                      {withOccurrenceKeys(line.reasons, (reason) => reason).map(
                        ({ key, item: reason }) => (
                          <span
                            key={key}
                            className="text-xs text-muted-foreground"
                          >
                            {reason}
                          </span>
                        )
                      )}
                      {line.paths ? (
                        <span className="font-mono text-11 break-words text-muted-foreground">
                          {line.paths}
                        </span>
                      ) : null}
                    </span>
                  </li>
                )
              })}
            </ul>
          )}
          {lines.length === 0 ? null : (
            <div className="border-b px-3.5">
              <ButtonPager
                paging={paging}
                total={lines.length}
                noun="panels"
                busy={busy}
              />
            </div>
          )}
        </TabsContent>
      </Tabs>
      {hasBlocks ? (
        <div className="border-b px-3.5 py-3 last:border-b-0">
          <button
            type="button"
            aria-expanded={showBlocks}
            aria-controls={`${id}-blocks`}
            className="rounded-sm text-xs text-muted-foreground underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
            onClick={() => setShowBlocks((open) => !open)}
          >
            {showBlocks
              ? "Hide every option"
              : "Show every option, block by block"}
          </button>
          {showBlocks ? (
            <div id={`${id}-blocks`} className="mt-2">
              <BlockList report={report} />
            </div>
          ) : null}
        </div>
      ) : null}
      {waitsInRepairQueue ? (
        <p className="border-t px-3.5 py-3">
          <Link
            to="/dashboards"
            search={{ kind: importedFilter }}
            className="text-13 font-medium text-foreground hover:text-muted-foreground"
          >
            Open the repair queue
          </Link>
        </p>
      ) : null}
    </section>
  )
}
