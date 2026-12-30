import type { RefObject } from "react"

import { Composer } from "@/conversation/composer"
import { followUpPlaceholder } from "@/conversation/composer-run"
import { ungated } from "@/conversation/delivery"
import type { Opens, Subject, TurnScope } from "@/conversation/send-plan"
import { useComposer } from "@/conversation/use-composer"
import { useNarrow } from "@/lib/use-narrow"
import type { ObservebaseRequest } from "@/observebase/queries"

import type { ContextChip } from "./context-chips"
import {
  runChips,
  type AskedRun,
  panelChips,
  panelTarget,
  useFocusOnPanel,
  usePanelThings,
  type ChatPanel,
} from "./panel-target"
import { useReuseText, type ReuseText } from "./reuse-text"

const answerPlaceholder = "Choose above, or type your answer"
export const dashboardAsk = "Ask about this dashboard"

export type PageBeside = {
  chips: readonly ContextChip[]
  scope: TurnScope
  range: { from: string; to: string }
  placeholder: string
}

export type ComposerState = {
  active: boolean
  replaying: boolean
  afterFinding: boolean
  scoped: boolean
  queued: boolean
}

export function ConversationComposer({
  chatId,
  subject,
  dashboardTitle,
  panel,
  run = null,
  beside,
  askedBy,
  state,
  runningRequestId,
  size = "full",
  reuse,
  autoFocus = false,
  onSent,
}: {
  chatId: string | null
  subject: Subject | null
  dashboardTitle: string | undefined
  panel: ChatPanel | null
  run?: AskedRun | null
  beside?: PageBeside | undefined
  askedBy?: string | undefined
  state: ComposerState
  runningRequestId?: string | undefined
  size?: "full" | "line"
  reuse?: RefObject<ReuseText | null>
  autoFocus?: boolean
  onSent: (request: ObservebaseRequest, opens: Opens) => void | Promise<void>
}) {
  const narrow = useNarrow()
  const dashboardId = subject?.kind === "dashboard" ? subject.id : null
  const contextChips = [
    ...(dashboardTitle === undefined || dashboardId === null
      ? []
      : [
          {
            id: "dashboard",
            label: `Dashboard: ${dashboardTitle}`,
            covers: { kind: "dashboard" as const, id: dashboardId },
          },
        ]),
    ...panelChips(panel),
    ...runChips(run),
    ...(beside?.chips ?? []),
  ]
  const model = useComposer({
    subject,
    place: {
      kind: "chat",
      chatId,
      ...(askedBy === undefined ? {} : { asking: { name: askedBy } }),
    },
    target: panelTarget(panel),
    contextChips,
    ...(beside === undefined
      ? {}
      : { scope: beside.scope, range: beside.range }),
    gate: ungated,
    runningRequestId,
    queues: state.active,
    onSent: (sent) => {
      run?.onRemove()
      return sent.via === "chat" ? onSent(sent.request, sent.opens) : undefined
    },
  })
  useFocusOnPanel(panel, model.field)
  useFocusOnPanel(run, model.field)
  useReuseText(reuse, model)
  const things = usePanelThings(dashboardId)
  const about =
    subject?.kind === "dashboard" || subject?.kind === "observation"
      ? subject.kind
      : null
  return (
    <Composer
      model={model}
      size={size}
      rows={2}
      autoFocus={autoFocus}
      things={things}
      placeholder={
        model.answering
          ? answerPlaceholder
          : beside !== undefined
            ? beside.placeholder
            : size === "line"
              ? dashboardAsk
              : followUpPlaceholder({
                  active: state.active,
                  command: model.command,
                  about,
                  dashboardTitle,
                  replaying: state.replaying,
                  afterFinding: state.afterFinding,
                  scoped: state.scoped,
                  narrow,
                  queued: state.queued,
                })
      }
    />
  )
}

export function chatSubject(
  about:
    { dashboard_id: string | null; observation_id: string | null } | undefined
): Subject | null {
  if (about?.dashboard_id != null) {
    return { kind: "dashboard", id: about.dashboard_id }
  }
  if (about?.observation_id != null) {
    return { kind: "observation", id: about.observation_id }
  }
  return null
}
