import {
  useCallback,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react"
import { useQueryClient } from "@tanstack/react-query"
import { ArrowLeftIcon, Maximize2Icon } from "lucide-react"

import { ApiError, loadProblemText } from "@/api/errors"
import { chatKeys } from "@/api/keys"
import { evidenceItems } from "@/runs/claims-model"
import { RailLedger } from "@/runs/evidence-rail-ledger"
import { ledgerRows } from "@/runs/evidence-rail-model"
import { useRailStore } from "@/runs/rail-store"
import { Button } from "@/components/ui/button"
import { LoadProblem } from "@/components/load-problem"
import { Skeleton } from "@/components/ui/skeleton"
import { Count } from "@/components/ui/count"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { couldNotLoad } from "@/lib/copy"
import { isOneOf } from "@/lib/parse"
import { useDocumentTitle } from "@/lib/document-title"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import { useObservebaseRequest } from "@/observebase/queries"
import { StepRerunButton } from "@/observebase/request-actions"
import type { ObservebaseRequest } from "@/observebase/queries"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { SidePanel } from "@/shell/side-panel"
import { TopRowActions } from "@/shell/top-row-actions"
import { TopRowLead } from "@/shell/top-row-lead"
import {
  TopRowTitle,
  topRowCrumbClass,
  topRowTitleClass,
} from "@/shell/top-row-title"

import { RunEvidence } from "./run-evidence"
import { RunTrace } from "./run-trace"
import {
  evidenceRows,
  rerunWindow,
  runSubline,
  runTabs,
  shownRunTabs,
  type RunTab,
} from "./run-trace-model"
import { isWorking } from "../chat-messages"
import { useChat } from "../chats-queries"
import { useCloseRun, useOpenRun, useRunPageView } from "./use-open-run"

const tabLabels: Record<RunTab, string> = {
  trace: "Trace",
  hypotheses: "Hypotheses",
  evidence: "Evidence",
}

type Reveal = { tab: "trace"; step: number } | { tab: "evidence"; id: string }

function RunBody({ request }: { request: ObservebaseRequest }) {
  const [tab, setTab] = useState<RunTab>("trace")
  const [open, setOpen] = useState<ReadonlySet<number>>(new Set())
  const [highlighted, setHighlighted] = useState<string | null>(null)
  const [reveal, setReveal] = useState<Reveal | null>(null)
  const rows = evidenceRows(request)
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
  const items = useMemo(
    () => (request.finding == null ? [] : evidenceItems(request.finding)),
    [request.finding]
  )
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

  return (
    <Tabs
      value={tab}
      onValueChange={(next) => {
        if (isOneOf(runTabs, next)) setTab(next)
      }}
      className="gap-3"
    >
      <TabsList className="self-start">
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
          <RailLedger rows={ledger} items={items} onPick={showEvidence} />
        </TabsContent>
      )}
      <TabsContent value="evidence">
        <RunEvidence
          requestId={request.id}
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

function RunHeaderActions({
  chatId,
  request,
}: {
  chatId: string
  request: ObservebaseRequest
}) {
  const queryClient = useQueryClient()
  const openRun = useOpenRun()
  const window = rerunWindow(request)
  if (window === null) return null
  return (
    <StepRerunButton
      request={request}
      label="Re-run"
      window={window}
      look="header"
      onRerun={(next) => {
        void queryClient.invalidateQueries({
          queryKey: chatKeys.messages(chatId),
        })
        openRun(next.id)
      }}
    />
  )
}

function RunPage({
  chatId,
  request,
  description,
  body,
}: {
  chatId: string
  request: ObservebaseRequest | undefined
  description: string | undefined
  body: ReactNode
}) {
  const view = useRunPageView()
  const close = useCloseRun()
  const title = useChat(chatId).data?.chat.title ?? "Chat"
  useDocumentTitle("Run")
  return (
    <>
      <TopRowLead>
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label={`Back to ${title}`}
          className="mr-1 -ml-1.5"
          onClick={() => view(false)}
        >
          <ArrowLeftIcon aria-hidden="true" />
        </Button>
      </TopRowLead>
      <TopRowTitle>
        <button
          type="button"
          onClick={close}
          className={cn(
            topRowCrumbClass,
            "rounded-control text-13 text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          )}
        >
          {title}
        </button>
        <span aria-hidden="true" className="shrink-0 text-muted-foreground">
          /
        </span>
        <span aria-current="page" className={topRowTitleClass}>
          Run
        </span>
      </TopRowTitle>
      <TopRowActions>
        {request === undefined ? null : (
          <RunHeaderActions chatId={chatId} request={request} />
        )}
      </TopRowActions>
      <div className="mx-auto flex w-full max-w-[820px] flex-col gap-3 px-6 pt-4 pb-10">
        <header>
          <h1 className="text-lg font-semibold">Run</h1>
          {description === undefined ? null : (
            <p className="text-xs text-muted-foreground">{description}</p>
          )}
        </header>
        {body}
      </div>
    </>
  )
}

function useRunBody(runId: string): {
  request: ObservebaseRequest | undefined
  description: string | undefined
  body: ReactNode
} {
  const query = useObservebaseRequest(runId)
  const request = query.data
  if (request !== undefined) {
    return {
      request,
      description: runSubline(request),
      body: <RunBody key={request.id} request={request} />,
    }
  }
  const missing = query.error instanceof ApiError && query.error.status === 404
  return {
    request,
    description: undefined,
    body: query.isError ? (
      <LoadProblem
        title={missing ? "Run not found" : couldNotLoad("this run")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : (
      <div aria-busy="true">
        <Skeleton className="h-24 w-full rounded-card" />
      </div>
    ),
  }
}

function useHeldRail() {
  const hold = useRailStore((state) => state.hold)
  const release = useRailStore((state) => state.release)
  useEffect(() => {
    hold()
    return release
  }, [hold, release])
}

export function TracePanel({
  runId,
  onClose,
}: {
  runId: string
  onClose: () => void
}) {
  const { description, body } = useRunBody(runId)
  useHeldRail()
  return (
    <SidePanel
      title="Run"
      kind="run"
      panelKey="run"
      stacked="beside"
      description={description}
      onClose={onClose}
    >
      {body}
    </SidePanel>
  )
}

export function RunPanel({
  chatId,
  runId,
  page = false,
}: {
  chatId: string
  runId: string
  page?: boolean
}) {
  const narrow = useNarrow()
  const { request, description, body } = useRunBody(runId)
  const close = useCloseRun()
  const view = useRunPageView()
  useHeldRail()
  if (page && !narrow) {
    return (
      <RunPage
        chatId={chatId}
        request={request}
        description={description}
        body={body}
      />
    )
  }
  if (narrow) {
    return (
      <Sheet
        open
        onOpenChange={(next) => {
          if (!next) close()
        }}
      >
        <SheetContent
          side="bottom"
          className="h-svh gap-0 rounded-none border-t-0 bg-background"
        >
          <SheetHeader className="pr-14">
            <SheetTitle>Run</SheetTitle>
            {description === undefined ? null : (
              <SheetDescription className="text-xs">
                {description}
              </SheetDescription>
            )}
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-6">{body}</div>
        </SheetContent>
      </Sheet>
    )
  }

  return (
    <SidePanel
      title="Run"
      kind="run"
      panelKey="run"
      description={description}
      controls={
        <>
          {request === undefined ? null : (
            <RunHeaderActions chatId={chatId} request={request} />
          )}
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label="Open as a page"
            title="Open as a page"
            onClick={() => view(true)}
          >
            <Maximize2Icon aria-hidden="true" />
          </Button>
        </>
      }
      onClose={close}
    >
      {body}
    </SidePanel>
  )
}
