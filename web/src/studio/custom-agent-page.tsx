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
import type { AskedAbout } from "@/chat/conversation-body"
import { OpenThread } from "@/chat/thread/open-thread"
import { OpenThreadList } from "@/chat/thread/open-thread-list"
import {
  useThreadList,
  useThreadListEndsWith,
} from "@/chat/thread/thread-list-store"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import type { PanelToggle } from "@/chat/thread/thread-view"
import { WakeCard } from "@/chat/thread/wake-card"
import { rightPanelMin } from "@/components/dock/panel-width"
import { Button, buttonVariants } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import { useFeedKeeper } from "@/lib/feed-place"
import { cn } from "@/lib/utils"
import { TopRowActions } from "@/shell/top-row-actions"
import { TopRowLead } from "@/shell/top-row-lead"
import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"

import { AgentChat } from "./agent-chat"
import { AgentDeleted } from "./agent-deleted"
import { AskAboutRun } from "./ask-about-run"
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
import {
  customAgentStateText,
  customAgentTone,
  mayDo,
  takesQuestions,
} from "./state"

const dotClass = {
  ok: "bg-status-ok",
  warning: "bg-status-warning",
  critical: "bg-status-critical",
  running: "bg-primary",
  none: "bg-muted-foreground",
} as const

const panelLabelWhenRoomy = "@max-[40rem]/top:sr-only"
const panelIconWhenTight = "@max-[40rem]/top:min-w-8 @max-[40rem]/top:px-1.5"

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
        variant="outline"
        size="icon"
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
        variant="outline"
        size="icon"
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
            className={cn(
              buttonVariants({ variant: "outline" }),
              "narrow:w-8 narrow:px-0"
            )}
          >
            <SlidersHorizontalIcon aria-hidden="true" />
            <span className="narrow:sr-only">Setup</span>
          </Link>
        )}
        <PauseOrResume agent={agent} />
        {mayDo(agent, "run") ? <RunNowButton agent={agent} /> : null}
        {panel === undefined ? null : (
          <Button
            type="button"
            variant="outline"
            aria-pressed={panel.shown}
            aria-label={`${panel.label} panel, ${panel.shown ? "shown" : "hidden"}`}
            title={panel.label}
            className={cn(panelIconWhenTight, panel.shown && "bg-muted")}
            onClick={panel.onToggle}
          >
            <PanelRightIcon aria-hidden="true" />
            <span className={panelLabelWhenRoomy}>{panel.label}</span>
            {panel.count ? (
              <Count value={panel.count} className="narrow:hidden" />
            ) : null}
          </Button>
        )}
        {mayDo(agent, "delete") ? <DeleteAgentMenu agent={agent} /> : null}
      </TopRowActions>
    </>
  )
}

export function CustomAgentPage({
  id,
  threadId,
  threadChatId,
  message,
  about,
  onCloseThread,
}: {
  id: string
  threadId: string | undefined
  threadChatId: string | undefined
  message: string | undefined
  about: AskedAbout
  onCloseThread: () => void
}) {
  const { toggle, panel } = useAgentObservation(id)
  const placement = useThreadPlacement({
    otherPanels: panel === null ? [] : [rightPanelMin],
  })
  const feedPlace = useFeedKeeper(id)
  useThreadListEndsWith(id)
  const listedChatId = useThreadList((state) => state.chatId)
  const page = (agent: CustomAgent | CustomAgentSummary) => {
    const whole = isWholeAgent(agent) ? agent : null
    const runsChatId = whole?.chat_id ?? null
    const chatId = threadChatId ?? runsChatId
    const thread =
      threadId === undefined || chatId === null ? null : { chatId, threadId }
    const listed = thread === null ? listedChatId : null
    const chatShown =
      (thread === null && listed === null) || placement.at === "beside"
    return (
      <>
        {chatShown ? <AgentTopBar agent={agent} panel={toggle} /> : null}
        {whole?.deleted_at !== undefined ? (
          <AgentDeleted kept />
        ) : chatShown ? (
          <h1 className="sr-only narrow:not-sr-only narrow:px-4 narrow:text-xl/8 narrow:font-semibold">
            {agent.name}
          </h1>
        ) : null}
        {chatShown ? (
          <AgentChat
            agent={agent}
            message={message}
            about={about}
            openThreadId={threadId}
            place={feedPlace}
          />
        ) : null}
        {thread === null ? null : (
          <OpenThread
            {...thread}
            place={
              thread.chatId === runsChatId
                ? {
                    kind: "agent",
                    customAgentId: id,
                    threadId: thread.threadId,
                  }
                : { kind: "agent-chat", customAgentId: id, ...thread }
            }
            placement={placement}
            parentLabel={agent.name}
            panel={toggle}
            wake={
              whole === null || thread.chatId !== runsChatId
                ? undefined
                : (request) => (
                    <WakeCard
                      agent={whole}
                      threadId={thread.threadId}
                      request={request}
                    />
                  )
            }
            ask={
              whole === null || !takesQuestions(whole)
                ? undefined
                : (runId) => (
                    <AskAboutRun
                      agentId={id}
                      runId={runId}
                      beside={
                        placement.at === "beside"
                          ? { chat: thread.chatId, thread: thread.threadId }
                          : undefined
                      }
                    />
                  )
            }
            onClose={onCloseThread}
          />
        )}
        {listed === null ? null : (
          <OpenThreadList
            source={{
              kind: "chat",
              chatId: listed,
              opensIn: { kind: "agent", customAgentId: id },
            }}
            look={
              placement.at === "beside"
                ? { at: "beside", foldsSidebar: placement.foldsSidebar }
                : { at: "page" }
            }
            backLabel={`Back to ${agent.name}`}
          />
        )}
        {panel}
      </>
    )
  }
  return (
    <CustomAgentGate id={id} summary={page}>
      {page}
    </CustomAgentGate>
  )
}
