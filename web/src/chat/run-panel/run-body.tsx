import { Fragment, useCallback, useMemo, useState } from "react"

import { Count } from "@/components/ui/count"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { isOneOf } from "@/lib/parse"
import {
  useModelCatalogue,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { HypothesisList } from "@/runs/hypothesis-list"
import { ledgerRows } from "@/runs/evidence-model"

import { isWorking } from "../chat-messages"
import { RunEvidence } from "./run-evidence"
import { useRunTarget, type RunTarget } from "./run-target"
import { RunTrace } from "./run-trace"
import {
  evidenceRows,
  runFacts,
  runTabs,
  shownRunTabs,
  type RunFact,
  type RunTab,
} from "./run-trace-model"
import { useDatasourceNames } from "./use-datasource-names"

const tabLabels: Record<RunTab, string> = {
  trace: "Trace",
  hypotheses: "Hypotheses",
  evidence: "Evidence",
}

type Reveal = { tab: "trace"; step: number } | { tab: "evidence"; id: string }

export function FactList({
  label,
  facts,
}: {
  label: string
  facts: readonly RunFact[]
}) {
  return (
    <dl
      aria-label={label}
      className="m-0 grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-1.5 text-13"
    >
      {facts.map(({ label, value }) => (
        <Fragment key={label}>
          <dt className="text-muted-foreground">{label}</dt>
          <dd className="m-0 wrap-anywhere">{value}</dd>
        </Fragment>
      ))}
    </dl>
  )
}

function Facts({ request }: { request: ObservebaseRequest }) {
  const models = useModelCatalogue().data?.models
  const facts = runFacts(request, models, useDatasourceNames())
  return <FactList label="Run summary" facts={facts} />
}

export function RunBody({ request }: { request: ObservebaseRequest }) {
  const [tab, setTab] = useState<RunTab>("trace")
  const [open, setOpen] = useState<ReadonlySet<number>>(new Set())
  const [highlighted, setHighlighted] = useState<string | null>(null)
  const [reveal, setReveal] = useState<Reveal | null>(null)
  const finding = request.finding ?? null
  const rows = evidenceRows(finding, request.steps)
  const citedIds = new Set(rows.map((row) => row.item.id))
  const ledger = useMemo(
    () =>
      ledgerRows(
        request.usage ?? null,
        request.finding?.hypotheses ?? [],
        !isWorking(request.state)
      ),
    [request]
  )
  const items = rows.map((row) => row.item)
  const tabs = shownRunTabs(ledger.length)
  const counts: Record<RunTab, number> = {
    trace: request.steps.length,
    hypotheses: ledger.length,
    evidence: rows.length,
  }
  const revealed = useCallback(() => setReveal(null), [])

  function toggle(index: number) {
    setOpen((current) => {
      const next = new Set(current)
      if (next.has(index)) next.delete(index)
      else next.add(index)
      return next
    })
  }

  function showStep(index: number) {
    setOpen((current) => new Set(current).add(index))
    setTab("trace")
    setReveal({ tab: "trace", step: index })
  }

  function showEvidence(id: string) {
    setHighlighted(id)
    setTab("evidence")
    setReveal({ tab: "evidence", id })
  }

  const target = useRunTarget((state) =>
    state.target?.id === request.id ? state.target : null
  )
  const [followed, setFollowed] = useState<RunTarget | null>(null)
  if (target !== null && target !== followed) {
    setFollowed(target)
    if (target.evidenceId === null) setTab("trace")
    else showEvidence(target.evidenceId)
  }

  return (
    <Tabs
      value={tab}
      onValueChange={(next) => {
        if (isOneOf(runTabs, next)) setTab(next)
      }}
      className="gap-3"
    >
      <Facts request={request} />
      <TabsList className="mt-1 self-start">
        {tabs.map((entry) => (
          <TabsTrigger key={entry} value={entry}>
            {tabLabels[entry]}
            <Count value={counts[entry]} />
          </TabsTrigger>
        ))}
      </TabsList>
      <TabsContent value="trace">
        <RunTrace
          request={request}
          open={open}
          citedIds={citedIds}
          reveal={reveal?.tab === "trace" ? reveal.step : null}
          onToggle={toggle}
          onCite={showEvidence}
          onRevealed={revealed}
        />
      </TabsContent>
      {ledger.length === 0 ? null : (
        <TabsContent value="hypotheses" className="px-4">
          <HypothesisList rows={ledger} items={items} onPick={showEvidence} />
        </TabsContent>
      )}
      <TabsContent value="evidence">
        <RunEvidence
          ownerId={request.id}
          finding={finding}
          rows={rows}
          highlighted={highlighted}
          reveal={reveal?.tab === "evidence" ? reveal.id : null}
          onShowStep={showStep}
          onRevealed={revealed}
        />
      </TabsContent>
    </Tabs>
  )
}
