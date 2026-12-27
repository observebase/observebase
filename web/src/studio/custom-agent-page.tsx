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
import { AgentRunRoute } from "@/chat/thread/agent-run-route"
import { ThreadPane } from "@/chat/thread/thread-pane"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import type { PanelToggle } from "@/chat/thread/thread-view"
import { rightPanelMin } from "@/components/dock/panel-width"
import { Button, buttonVariants } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import { TopRowActions } from "@/shell/top-row-actions"
import { TopRowLead } from "@/shell/top-row-lead"
import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"

import { AgentChat } from "./agent-chat"
import { AgentDeleted } from "./agent-deleted"
import { useAgentObservation } from "./agent-observation-panel"
import {
  customAgentProblems,
  usePauseCustomAgent,
  useResumeCustomAgent,
  type CustomAgent,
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
const panelIconWhenTight = "@max-[40rem]/top:w-7 @max-[40rem]/top:px-0"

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

function PauseOrResume({ agent }: { agent: CustomAgent }) {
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
  agent: CustomAgent
  panel: PanelToggle | undefined
}) {
  const deleted = agent.deleted_at !== undefined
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
        {deleted ? null : (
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
  const { at, foldsSidebar } = useThreadPlacement({
    otherPanels: panel === null ? [] : [rightPanelMin],
  })
  if (threadId !== undefined && at !== "beside") {
    return (
      <>
        <AgentRunRoute customAgentId={id} threadId={threadId} panel={toggle} />
        {panel}
      </>
    )
  }
  return (
    <CustomAgentGate id={id}>
      {(agent) => (
        <>
          <AgentTopBar agent={agent} panel={toggle} />
          {agent.deleted_at === undefined ? (
            <h1 className="sr-only">{agent.name}</h1>
          ) : (
            <AgentDeleted kept />
          )}
          <AgentChat agent={agent} openThreadId={threadId} />
          {threadId === undefined || agent.chat_id === null ? null : (
            <ThreadPane
              chatId={agent.chat_id}
              threadId={threadId}
              place={{ kind: "agent", customAgentId: id, threadId }}
              parentLabel={agent.name}
              foldsSidebar={foldsSidebar}
              onClose={onCloseThread}
            />
          )}
          {panel}
        </>
      )}
    </CustomAgentGate>
  )
}
