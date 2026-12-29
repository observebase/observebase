import { Link } from "@tanstack/react-router"
import {
  ArrowLeftIcon,
  PanelRightIcon,
  PauseIcon,
  PlayIcon,
  SlidersHorizontalIcon,
} from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { OpenThread } from "@/chat/thread/open-thread"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import type { PanelToggle } from "@/chat/thread/thread-view"
import { WakeCard } from "@/chat/thread/wake-card"
import { EmptyState } from "@/components/empty-state"
import { rightPanelMin } from "@/components/dock/panel-width"
import { Button, buttonVariants } from "@/components/ui/button"
import { useFeedKeeper } from "@/lib/feed-place"
import { cn } from "@/lib/utils"
import { TopRowActions } from "@/shell/top-row-actions"
import { TopRowLead } from "@/shell/top-row-lead"
import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"

import { AgentAskDock, AgentChat } from "./agent-chat"
import { AgentDeleted } from "./agent-deleted"
import { useAgentObservation } from "./agent-observation-panel"
import {
  customAgentProblems,
  isWholeAgent,
  usePauseCustomAgent,
  useResumeCustomAgent,
  type CustomAgent,
  type CustomAgentSummary,
} from "./queries"
import { RunNowButton } from "./run-now-button"
import { CustomAgentGate } from "./custom-agent-gate"
import { DeleteAgentMenu } from "./delete-agent"
import { mayDo, customAgentStateText, customAgentTone } from "./state"

const dotClass = {
  ok: "bg-status-ok",
  warning: "bg-status-warning",
  critical: "bg-status-critical",
  running: "bg-primary",
  none: "bg-muted-foreground",
} as const

const panelLabelWhenRoomy = "@max-[40rem]/top:sr-only"
const panelIconWhenTight = "@max-[40rem]/top:min-w-7 @max-[40rem]/top:px-1.5"

function StateDot({ state }: { state: CustomAgent["state"] }) {
  const text = customAgentStateText[state]
  return (
    <span title={text} aria-label={text} className="flex">
      <span
        aria-hidden="true"
        className={cn(
          "size-2 flex-none rounded-full",
          dotClass[customAgentTone[state]]
        )}
      />
    </span>
  )
}

function PauseOrResume({ agent }: { agent: CustomAgentSummary }) {
  const pause = usePauseCustomAgent()
  const resume = useResumeCustomAgent()
  const fail = (error: unknown) =>
    toast.error(problemText(error, customAgentProblems))
  if (mayDo(agent, "pause")) {
    return (
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label="Pause"
        title="Pause"
        disabled={pause.isPending}
        onClick={() => pause.mutate(agent.id, { onError: fail })}
      >
        <PauseIcon aria-hidden="true" />
      </Button>
    )
  }
  if (mayDo(agent, "resume")) {
    return (
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label="Resume"
        title="Resume"
        disabled={resume.isPending}
        onClick={() => resume.mutate(agent.id, { onError: fail })}
      >
        <PlayIcon aria-hidden="true" />
      </Button>
    )
  }
  return null
}

function AgentTopBar({
  agent,
  panel,
}: {
  agent: CustomAgent | CustomAgentSummary
  panel: PanelToggle | undefined
}) {
  const whole = isWholeAgent(agent)
  const deleted = whole && agent.deleted_at !== undefined
  return (
    <>
      <TopRowLead>
        <Link
          to="/agents"
          aria-label="Back to Agent Studio"
          className={cn(
            buttonVariants({ variant: "ghost", size: "icon-xs" }),
            "mr-1 -ml-1.5"
          )}
        >
          <ArrowLeftIcon aria-hidden="true" />
        </Link>
      </TopRowLead>
      <TopRowTitle>
        <span aria-current="page" className={topRowTitleClass}>
          {agent.name}
        </span>
        {deleted ? null : <StateDot state={agent.state} />}
      </TopRowTitle>
      <TopRowActions>
        {deleted || !whole ? null : (
          <Link
            to="/agents/custom/$customAgentId/setup"
            params={{ customAgentId: agent.id }}
            className={cn(buttonVariants({ variant: "outline", size: "sm" }))}
          >
            <SlidersHorizontalIcon aria-hidden="true" />
            Setup
          </Link>
        )}
        <PauseOrResume agent={agent} />
        {mayDo(agent, "run") ? <RunNowButton agent={agent} /> : null}
        {panel === undefined ? null : (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            aria-pressed={panel.shown}
            aria-label={`${panel.label} panel, ${panel.shown ? "shown" : "hidden"}`}
            title={panel.label}
            className={cn(panelIconWhenTight, panel.shown && "bg-muted")}
            onClick={panel.onToggle}
          >
            <PanelRightIcon aria-hidden="true" />
            <span className={panelLabelWhenRoomy}>{panel.label}</span>
          </Button>
        )}
        {mayDo(agent, "delete") ? (
          <DeleteAgentMenu agent={agent} size="icon-sm" />
        ) : null}
      </TopRowActions>
    </>
  )
}

function AgentSummaryBody({ agent }: { agent: CustomAgentSummary }) {
  return (
    <>
      <AgentTopBar agent={agent} panel={undefined} />
      <h1 className="sr-only">{agent.name}</h1>
      <div className="mx-auto flex min-h-full w-full max-w-[820px] flex-col">
        <div className="flex-1">
          <EmptyState title="Its runs and setup are open only to people who can view its observation." />
        </div>
        <AgentAskDock agent={agent} />
      </div>
    </>
  )
}

export function CustomAgentPage({
  id,
  threadId,
  onCloseThread,
}: {
  id: string
  threadId: string | undefined
  onCloseThread: () => void
}) {
  const { toggle, panel } = useAgentObservation(id, threadId)
  const placement = useThreadPlacement({
    otherPanels: panel === null ? [] : [rightPanelMin],
  })
  const feedPlace = useFeedKeeper(id)
  return (
    <CustomAgentGate
      id={id}
      summary={(agent) => <AgentSummaryBody agent={agent} />}
    >
      {(agent) => {
        const thread =
          threadId === undefined || agent.chat_id === null
            ? null
            : { chatId: agent.chat_id, threadId }
        const chatShown = thread === null || placement.at === "beside"
        return (
          <>
            {chatShown ? <AgentTopBar agent={agent} panel={toggle} /> : null}
            {agent.deleted_at !== undefined ? (
              <AgentDeleted kept />
            ) : chatShown ? (
              <h1 className="sr-only">{agent.name}</h1>
            ) : null}
            {chatShown ? (
              <AgentChat
                agent={agent}
                openThreadId={threadId}
                place={feedPlace}
              />
            ) : null}
            {thread === null ? null : (
              <OpenThread
                {...thread}
                place={{
                  kind: "agent",
                  customAgentId: id,
                  threadId: thread.threadId,
                }}
                placement={placement}
                parentLabel={agent.name}
                panel={toggle}
                wake={(request) => (
                  <WakeCard
                    agent={agent}
                    threadId={thread.threadId}
                    request={request}
                  />
                )}
                onClose={onCloseThread}
              />
            )}
            {panel}
          </>
        )
      }}
    </CustomAgentGate>
  )
}
