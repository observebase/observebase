import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react"
import { useQueries, useQuery } from "@tanstack/react-query"
import { PanelRightIcon, XIcon } from "lucide-react"

import { useViewportWidth } from "@/activity/activity-store"
import { railPanelWidth } from "@/components/dock/panel-width"
import { Button } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { evidencePanels, type Answer } from "@/answers/queries"
import { closeInboxIfOpen, useInboxPanelOpen } from "@/inbox/inbox-panel-store"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { privateChatText, runWords } from "@/observebase/run-words"
import { useRunEvents } from "@/observebase/use-run-events"
import { usePromptPanel } from "@/prompts/prompt-panel-store"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { isOneOf } from "@/lib/parse"
import { agentZone } from "@/lib/preferences"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import { SidePanel } from "@/shell/side-panel"
import { useSidebarStore } from "@/shell/sidebar-store"
import { TopRowActions } from "@/shell/top-row-actions"
import { useFoldedByWidth } from "@/shell/use-folded"
import { useAskInChat } from "@/chat/ask-again"
import { useChat } from "@/chat/chats-queries"
import { useHistoryPanel } from "@/chat/history-store"
import { mayHaveFinding } from "@/chat/turn-model"
import type { Subject } from "@/conversation/send-plan"

import { evidenceItems, type EvidenceItem } from "./claims-model"
import {
  ChatPinsContext,
  EvidenceRailContext,
  RailSlotContext,
  RunEvidenceContext,
  type ChatPins,
  type RailDiff,
  type RailRoute,
  type RailSlot,
} from "./evidence-context"
import { RailEvidenceItem, type RailLayout } from "./evidence-rail-item"
import { RailLedger } from "./evidence-rail-ledger"
import {
  evidenceRead,
  ledgerRows,
  liveRunId,
  railDiff,
  railDocks,
  railFigureId,
  railRun,
  readCount,
  shownSidebarWidth,
  pickedFirst,
  type LedgerRow,
} from "./evidence-rail-model"
import { EvidenceSheet, sheetGrabAttribute } from "./evidence-sheet"
import { PinLine } from "./pin-lines"
import { pinnedEntries } from "./pin-model"
import { chatPinsQuery, type EvidencePin } from "./pin-queries"
import { railTabs, useRailStore } from "./rail-store"
import { draftOf } from "@/scope/scope"
import { StepRows } from "./step-rows"

const runTitleLength = 60
const noPins: readonly EvidencePin[] = []
const noItems: readonly EvidenceItem[] = []

type RailTurn = {
  id: string
  summary: {
    status: "queued" | "running" | "succeeded" | "failed"
    kind?: "build" | "investigate" | undefined
    intent?: "ask" | "apply" | undefined
    result_kind: Parameters<typeof mayHaveFinding>[0]["result_kind"]
    prompt: string
    redacted: boolean
  }
}

type RailRunView = {
  id: string
  title: string
  finding: Answer | null
  detail: ObservebaseRequest | undefined
  live: boolean
  evidence: number
}

const focusWhereItIs: RefObject<HTMLElement | null> = {
  get current() {
    const active = document.activeElement
    return active instanceof HTMLElement ? active : null
  },
}

function useRailDocks(): boolean {
  const viewport = useViewportWidth()
  const folded = useFoldedByWidth()
  const width = useSidebarStore((state) => state.width)
  const collapsed = useSidebarStore((state) => state.collapsed)
  return railDocks(viewport, shownSidebarWidth({ width, collapsed, folded }))
}

function clipped(text: string): string {
  const chars = Array.from(text)
  return chars.length > runTitleLength
    ? `${chars.slice(0, runTitleLength - 1).join("")}…`
    : text
}

function revealInRail(elementId: string) {
  requestAnimationFrame(() => {
    const element = document.getElementById(elementId)
    if (element === null) return
    element.scrollIntoView({ block: "nearest" })
    element.focus({ preventScroll: true })
  })
}

function RunPicker({
  runs,
  value,
}: {
  runs: readonly RailRunView[]
  value: string
}) {
  const pick = useRailStore((state) => state.pick)
  const items = runs.map((run) => ({
    value: run.id,
    label: clipped(run.live ? `${run.title} (running)` : run.title),
  }))
  return (
    <Select
      items={items}
      value={value}
      onValueChange={(next) => {
        if (next !== null) pick(next, null)
      }}
    >
      <SelectTrigger size="sm" aria-label="Answer" className="w-full">
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function PinnedItem({
  item,
  onShow,
}: {
  item: EvidenceItem | null
  onShow: () => void
}) {
  if (item === null) {
    return <span className="text-muted-foreground">Evidence of an answer</span>
  }
  return (
    <button
      type="button"
      onClick={onShow}
      className="flex min-w-0 items-baseline gap-2 rounded-sm text-left outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="font-mono text-xs font-medium">{item.label}</span>
      <span className="min-w-0 wrap-anywhere">{item.title}</span>
    </button>
  )
}

function PinnedList({
  pins,
  runs,
}: {
  pins: readonly EvidencePin[]
  runs: readonly RailRunView[]
}) {
  const pick = useRailStore((state) => state.pick)
  const items = useMemo(
    () =>
      new Map(
        runs.flatMap((run) =>
          run.finding === null ? [] : [[run.id, evidenceItems(run.finding)]]
        )
      ),
    [runs]
  )
  const entries = pinnedEntries(pins, (requestId) => items.get(requestId))
  if (entries.length === 0) {
    return (
      <p className="text-13 text-muted-foreground">Nothing is pinned yet.</p>
    )
  }
  return (
    <ul aria-label="Pinned evidence" className="flex flex-col gap-3">
      {entries.map(({ pin, item }) => (
        <li key={pin.id} className="flex flex-col gap-0.5 text-13">
          <PinnedItem
            item={item}
            onShow={() => {
              if (item === null) return
              pick(pin.request_id, item.id)
              revealInRail(railFigureId(pin.request_id, item.id))
            }}
          />
          <span className="text-xs text-muted-foreground">
            <PinLine pin={pin} />
          </span>
        </li>
      ))}
    </ul>
  )
}

export function SavedEvidence({
  run,
  finding,
  layout,
}: {
  run: Pick<RailRunView, "id" | "detail">
  finding: Answer
  layout: RailLayout
}) {
  const items = useMemo(() => evidenceItems(finding), [finding])
  const panels = useMemo(() => evidencePanels(finding), [finding])
  const value = useMemo(
    () => ({ requestId: run.id, finding, panels }),
    [run.id, finding, panels]
  )
  const picked = useRailStore((state) =>
    state.picked?.runId === run.id ? state.picked.evidenceId : null
  )
  const pick = useRailStore((state) => state.pick)
  const steps = run.detail?.steps ?? []
  const expanded =
    items.find((item) => item.id === picked)?.id ?? items[0]?.id ?? null
  const shown = pickedFirst(items, expanded)
  return (
    <RunEvidenceContext value={value}>
      <ol
        aria-label="Evidence"
        className={cn("flex flex-col", layout === "panel" && "gap-3")}
      >
        {shown.map((item) => (
          <li
            key={item.id}
            className={
              layout === "sheet"
                ? cn(
                    "border-b px-4 py-1",
                    item.id === expanded &&
                      "border-l-2 border-l-selection-strong bg-selection pl-3.5 [&>figure]:border-l-0 [&>figure]:bg-transparent [&>figure]:pl-2"
                  )
                : undefined
            }
          >
            <RailEvidenceItem
              item={item}
              requestId={run.id}
              finding={finding}
              panel={panels[items.indexOf(item)]}
              step={evidenceRead(steps, item.id)}
              layout={layout}
              expanded={item.id === expanded}
              onExpand={() => {
                pick(run.id, item.id)
                revealInRail(railFigureId(run.id, item.id))
              }}
            />
          </li>
        ))}
      </ol>
    </RunEvidenceContext>
  )
}

function LiveReads({ run }: { run: RailRunView }) {
  useRunEvents(run.detail)
  const steps = run.detail?.steps ?? []
  const reads = readCount(steps)
  return (
    <div className="flex flex-col gap-3">
      <StepRows
        steps={steps.filter((step) => step.query !== undefined)}
        requestId={run.id}
        range={{ from: run.detail?.from ?? null, to: run.detail?.to ?? null }}
      />
      <p role="status" className="text-13 text-muted-foreground">
        {reads === 0 ? "Waiting on the first read" : "Waiting on the next read"}
      </p>
    </div>
  )
}

type RailSummary = {
  items: readonly EvidenceItem[]
  rows: readonly LedgerRow[]
  count: number
  description: string
}

function useRailSummary(
  run: RailRunView | null,
  runs: readonly RailRunView[]
): RailSummary {
  const finding = run?.finding ?? null
  const items = useMemo(
    () => (finding === null ? noItems : evidenceItems(finding)),
    [finding]
  )
  const rows = useMemo(
    () =>
      run === null
        ? []
        : ledgerRows(
            run.detail?.usage ?? null,
            finding?.hypotheses ?? [],
            !run.live
          ),
    [run, finding]
  )
  const count =
    run === null
      ? 0
      : finding === null
        ? readCount(run.detail?.steps ?? [])
        : items.length
  const description =
    run === null
      ? "What the proposal changes in the dashboard's Spec."
      : run.live && finding === null
        ? `${count} ${count === 1 ? "read" : "reads"} so far in the running answer.`
        : `${count} ${count === 1 ? "piece" : "pieces"} of evidence behind ${runs.length > 1 ? "the answer you picked" : "the answer"}.`
  return { items, rows, count, description }
}

function RailTabs({
  run,
  runs,
  pins,
  diff,
  onDiffTarget,
  summary: { items, rows, count },
  layout,
  onClose,
}: {
  run: RailRunView | null
  runs: readonly RailRunView[]
  pins: readonly EvidencePin[]
  diff: RailDiff | null
  onDiffTarget: (element: HTMLElement | null) => void
  summary: RailSummary
  layout: RailLayout
  onClose?: () => void
}) {
  const chosenTab = useRailStore((state) => state.tab)
  const setTab = useRailStore((state) => state.setTab)
  const pick = useRailStore((state) => state.pick)
  const finding = run?.finding ?? null
  const sheet = layout === "sheet"
  const available = railTabs.filter((tab) => {
    switch (tab) {
      case "evidence":
        return run !== null
      case "ledger":
        return rows.length > 0
      case "diff":
        return diff !== null
      case "pinned":
        return true
    }
  })
  const wanted = chosenTab ?? (rows.length > 0 ? "ledger" : "evidence")
  const tab = available.includes(wanted) ? wanted : (available[0] ?? "pinned")
  const picker =
    run === null || runs.length < 2 ? null : (
      <RunPicker runs={runs} value={run.id} />
    )
  const padded = sheet ? "px-4 py-3" : null
  const contents = (
    <>
      {run === null ? null : (
        <TabsContent
          value="evidence"
          className={cn("flex flex-col", sheet ? null : "gap-4")}
        >
          {picker === null ? null : (
            <div className={sheet ? "px-4 pt-3 pb-1" : "contents"}>
              {picker}
            </div>
          )}
          {finding === null ? (
            <div className={padded ?? "contents"}>
              <LiveReads run={run} />
            </div>
          ) : (
            <SavedEvidence run={run} finding={finding} layout={layout} />
          )}
        </TabsContent>
      )}
      {run === null || rows.length === 0 ? null : (
        <TabsContent
          value="ledger"
          className={cn("flex flex-col gap-4", padded)}
        >
          {picker}
          <RailLedger
            rows={rows}
            items={items}
            onPick={(evidenceId) => {
              pick(run.id, evidenceId)
              revealInRail(railFigureId(run.id, evidenceId))
            }}
          />
        </TabsContent>
      )}
      {diff === null ? null : (
        <TabsContent
          value="diff"
          keepMounted
          className={cn("flex flex-col gap-3", padded)}
        >
          <p className="font-mono text-xs wrap-anywhere text-muted-foreground">
            {diff.header}
          </p>
          <div ref={onDiffTarget} />
        </TabsContent>
      )}
      <TabsContent value="pinned" className={padded ?? undefined}>
        <PinnedList pins={pins} runs={runs} />
      </TabsContent>
    </>
  )
  return (
    <Tabs
      value={tab}
      onValueChange={(next) => {
        if (isOneOf(railTabs, next)) setTab(next)
      }}
      className={sheet ? "min-h-0 flex-1 gap-0" : undefined}
    >
      <div
        {...(sheet ? { [sheetGrabAttribute]: "" } : {})}
        className={
          sheet
            ? "flex min-h-11 flex-none touch-none items-center border-b py-2 pr-14 pl-4"
            : "sticky top-0 z-10 -mx-4 flex h-11 flex-none items-center border-b bg-background pr-12 pl-4"
        }
      >
        <TabsList
          activateOnFocus
          aria-label="Evidence rail"
          className="max-w-full [scrollbar-width:none] overflow-x-auto"
        >
          {run === null ? null : (
            <TabsTrigger value="evidence">
              Evidence
              <Count value={count} />
            </TabsTrigger>
          )}
          {rows.length === 0 ? null : (
            <TabsTrigger value="ledger">
              Ledger
              <Count value={rows.length} />
            </TabsTrigger>
          )}
          {diff === null ? null : (
            <TabsTrigger value="diff">Spec diff</TabsTrigger>
          )}
          <TabsTrigger value="pinned">
            Pinned
            <Count value={pins.length} />
          </TabsTrigger>
        </TabsList>
      </div>
      {onClose === undefined ? null : (
        <Button
          size="icon-sm"
          aria-label="Close"
          onClick={onClose}
          className="absolute top-2 right-3 z-20"
        >
          <XIcon aria-hidden="true" className="size-[15px]" />
        </Button>
      )}
      {sheet ? (
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
          {contents}
        </div>
      ) : (
        contents
      )}
    </Tabs>
  )
}

type RailContentProps = {
  run: RailRunView | null
  runs: readonly RailRunView[]
  pins: readonly EvidencePin[]
  diff: RailDiff | null
  onDiffTarget: (element: HTMLElement | null) => void
}

function RailPanel({
  hidden,
  focusHeading,
  trigger,
  ...content
}: RailContentProps & {
  hidden: boolean
  focusHeading: boolean
  trigger: RefObject<HTMLButtonElement | null>
}) {
  const setClosed = useRailStore((state) => state.setClosed)
  const summary = useRailSummary(content.run, content.runs)
  return (
    <SidePanel
      title="Evidence"
      panelKey="evidence-rail"
      kind="evidence-rail"
      initialWidth={railPanelWidth}
      description={summary.description}
      hidden={hidden}
      {...(focusHeading ? {} : { initialFocus: focusWhereItIs })}
      trigger={trigger}
      onClose={() => setClosed(true)}
      headless
    >
      <RailTabs
        {...content}
        summary={summary}
        layout="panel"
        onClose={() => setClosed(true)}
      />
    </SidePanel>
  )
}

function pickedFigure(): HTMLElement | true {
  const picked = useRailStore.getState().picked
  if (picked?.evidenceId == null) return true
  const figure = document.getElementById(
    railFigureId(picked.runId, picked.evidenceId)
  )
  if (figure === null) return true
  figure.scrollIntoView({ block: "nearest" })
  return figure
}

function RailSheet({
  open,
  held,
  ...content
}: RailContentProps & { open: boolean; held: boolean }) {
  const dismiss = useRailStore((state) => state.dismiss)
  const summary = useRailSummary(content.run, content.runs)
  return (
    <EvidenceSheet
      open={open}
      held={held}
      description={summary.description}
      onDismiss={dismiss}
      initialFocus={pickedFigure}
    >
      <RailTabs {...content} summary={summary} layout="sheet" />
    </EvidenceSheet>
  )
}

function subjectOf(
  chat:
    { dashboard_id: string | null; observation_id: string | null } | undefined
): Subject | null {
  if (chat?.dashboard_id != null) {
    return { kind: "dashboard", id: chat.dashboard_id }
  }
  if (chat?.observation_id != null) {
    return { kind: "observation", id: chat.observation_id }
  }
  return null
}

function useChatPinsValue(turns: readonly RailTurn[]): ChatPins | null {
  const first = turns[0]
  const root = useQuery({
    ...observebaseRequestQuery(first?.id ?? ""),
    enabled: first !== undefined,
    staleTime: 60_000,
  })
  const chatId = root.data?.chat_id ?? null
  const chat = useChat(chatId ?? undefined).data?.chat
  const pins = useQuery({
    ...chatPinsQuery(chatId ?? ""),
    enabled: chatId !== null,
  }).data
  const owner = chat?.read_only === false
  const zone = draftOf(chat?.scope, agentZone(undefined)).timeZone
  const active = turns.some(
    (turn) =>
      turn.summary.status === "queued" || turn.summary.status === "running"
  )
  const sent = useRef(false)
  const asker = useAskInChat({
    subject: subjectOf(chat),
    chatId: chatId ?? undefined,
    onSent: () => {
      sent.current = true
    },
  })
  const askable = owner && !active && !asker.pending
  const askInChat = useRef(asker.ask)
  useEffect(() => {
    askInChat.current = asker.ask
  })
  return useMemo(() => {
    if (chatId === null) return null
    return {
      chatId,
      pins: pins ?? noPins,
      canPin: owner,
      zone,
      ask: askable
        ? async (prompt: string) => {
            sent.current = false
            await askInChat.current(prompt)
            return sent.current
          }
        : null,
    }
  }, [chatId, pins, owner, zone, askable])
}

function useRailDiffs(): {
  diffs: readonly RailDiff[]
  register: RailSlot["register"]
} {
  const [diffs, setDiffs] = useState<readonly RailDiff[]>([])
  const register = useCallback((diff: RailDiff) => {
    setDiffs((current) => [
      ...current.filter((entry) => entry.requestId !== diff.requestId),
      diff,
    ])
    return () => {
      setDiffs((current) => current.filter((entry) => entry !== diff))
    }
  }, [])
  return { diffs, register }
}

export function EvidenceToggleLabel({ evidence }: { evidence: number | null }) {
  return (
    <>
      Evidence
      {evidence === null ? null : <Count value={evidence} />}
    </>
  )
}

export function EvidenceRail({
  turns,
  enabled,
  children,
}: {
  turns: readonly RailTurn[]
  enabled: boolean
  children: ReactNode
}) {
  const liveId = enabled ? liveRunId(turns) : null
  const candidates = enabled
    ? turns.filter(
        (turn) =>
          turn.id === liveId ||
          (turn.summary.status === "succeeded" &&
            !turn.summary.redacted &&
            mayHaveFinding(turn.summary))
      )
    : []
  const results = useQueries({
    queries: candidates.map((turn) => ({
      ...observebaseRequestQuery(turn.id),
      ...(turn.id === liveId ? {} : { staleTime: 60_000 }),
    })),
  })
  const views: RailRunView[] = candidates.flatMap((turn, index) => {
    const detail = results[index]?.data
    const finding = detail?.finding ?? null
    const live = turn.id === liveId
    if (finding === null && !live) return []
    return [
      {
        id: turn.id,
        title: runWords(turn.summary) ?? privateChatText,
        finding,
        detail,
        live,
        evidence:
          finding === null
            ? readCount(detail?.steps ?? [])
            : finding.evidence.length,
      },
    ]
  })
  const liveView = views.find((view) => view.live) ?? null
  const finished = views.filter((view) => !view.live)
  const docks = useRailDocks()
  const narrow = useNarrow()
  const closed = useRailStore((state) => state.closed)
  const summoned = useRailStore((state) => state.summoned)
  const setClosed = useRailStore((state) => state.setClosed)
  const pickedRun = useRailStore((state) => state.picked?.runId ?? null)
  const pickInStore = useRailStore((state) => state.pick)
  const showInSheet = useRailStore((state) => state.show)
  const openFloating = useRailStore((state) => state.openTab)
  const dismissFloating = useRailStore((state) => state.dismiss)
  const tab = useRailStore((state) => state.tab)
  const holding = useRailStore((state) => state.holds > 0)
  const historyOpen = useHistoryPanel((state) => state.open)
  const setHistoryOpen = useHistoryPanel((state) => state.setOpen)
  const promptOpen = usePromptPanel((state) => state.target !== null)
  const inboxOpen = useInboxPanelOpen()
  const trigger = useRef<HTMLButtonElement>(null)
  const [focusHeading, setFocusHeading] = useState(false)
  const [diffTarget, setDiffTarget] = useState<HTMLElement | null>(null)
  const { diffs, register } = useRailDiffs()
  const run =
    liveView !== null && pickedRun === liveView.id
      ? liveView
      : railRun(finished, pickedRun)
  const diff = railDiff(diffs, pickedRun, run?.id ?? null)
  const chatPins = useChatPinsValue(turns)
  const hasContent = run !== null || diff !== null
  const offered = enabled && docks && hasContent
  const docked = offered && !closed
  const floating = enabled && hasContent && !docks
  const sheet = floating && narrow
  const showing =
    !sheet && enabled && hasContent && !inboxOpen && (docked || summoned)
  const sheetOpen = sheet && summoned && !inboxOpen
  const toggled = offered || (floating && !narrow)
  const floatingShown = floating && showing && !historyOpen
  const hidden = historyOpen || promptOpen || holding
  const pickerRuns = views.filter((view) => view.live || view.evidence > 0)

  useEffect(() => {
    if (liveId !== null) pickInStore(liveId, null)
  }, [liveId, pickInStore])

  const route = useMemo<RailRoute>(
    () => ({
      routed: docked || floating,
      pick: (runId, evidenceId) => {
        setHistoryOpen(false)
        closeInboxIfOpen()
        if (docked) pickInStore(runId, evidenceId)
        else showInSheet(runId, evidenceId)
        revealInRail(railFigureId(runId, evidenceId))
      },
    }),
    [docked, floating, setHistoryOpen, pickInStore, showInSheet]
  )

  const slot = useMemo<RailSlot>(
    () => ({
      target: diffTarget,
      shown: showing || sheetOpen ? (diff?.requestId ?? null) : null,
      register,
    }),
    [diffTarget, showing, sheetOpen, diff?.requestId, register]
  )

  return (
    <EvidenceRailContext value={route}>
      <ChatPinsContext value={chatPins}>
        <RailSlotContext value={enabled ? slot : null}>
          {children}
          {toggled ? (
            <TopRowActions>
              <Button
                ref={trigger}
                variant="ghost"
                size="sm"
                className="h-[30px] gap-1.5 text-13"
                aria-pressed={
                  floating ? floatingShown : !closed && !historyOpen
                }
                onClick={() => {
                  if (floating) {
                    if (floatingShown) {
                      dismissFloating()
                      return
                    }
                    setHistoryOpen(false)
                    openFloating(tab ?? "evidence")
                    return
                  }
                  if (!closed && historyOpen) {
                    setHistoryOpen(false)
                    return
                  }
                  setFocusHeading(closed)
                  if (closed) setHistoryOpen(false)
                  setClosed(!closed)
                }}
              >
                <PanelRightIcon aria-hidden="true" />
                <EvidenceToggleLabel evidence={run?.evidence ?? null} />
              </Button>
            </TopRowActions>
          ) : null}
          {showing ? (
            <RailPanel
              run={run}
              runs={pickerRuns}
              pins={chatPins?.pins ?? noPins}
              diff={diff}
              onDiffTarget={setDiffTarget}
              hidden={hidden}
              focusHeading={focusHeading || !docked}
              trigger={trigger}
            />
          ) : null}
          {sheet ? (
            <RailSheet
              open={sheetOpen && !hidden}
              held={sheetOpen && hidden}
              run={run}
              runs={pickerRuns}
              pins={chatPins?.pins ?? noPins}
              diff={diff}
              onDiffTarget={setDiffTarget}
            />
          ) : null}
        </RailSlotContext>
      </ChatPinsContext>
    </EvidenceRailContext>
  )
}
