import { Link } from "@tanstack/react-router"
import { ArrowLeftIcon, SlidersHorizontalIcon } from "lucide-react"

import type { AskedAbout } from "@/chat/conversation-body"
import { OpenThread } from "@/chat/thread/open-thread"
import { OpenThreadList } from "@/chat/thread/open-thread-list"
import {
  useThreadList,
  useThreadListEndsWith,
} from "@/chat/thread/thread-list-store"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import { PanelItem, type PanelToggle } from "@/chat/thread/thread-menu"
import {
  ChatThreadsButton,
  ChatThreadsItem,
} from "@/chat/thread/threads-button"
import { WakeCard } from "@/chat/thread/wake-card"
import { rightPanelMin } from "@/components/dock/panel-width"
import { buttonVariants } from "@/components/ui/button"
import { DropdownMenuLinkItem } from "@/components/ui/dropdown-menu"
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
  isWholeAgent,
  useShownAgentChat,
  type CustomAgent,
  type CustomAgentSummary,
} from "./queries"
import { RunNowButton } from "./run-now-button"
import { CustomAgentGate } from "./custom-agent-gate"
import { AgentMenu } from "./agent-menu"
import { PauseOrResume } from "./pause-or-resume"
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

function AgentTopBar({
  agent,
  panel,
}: {
  agent: CustomAgent | CustomAgentSummary
  panel: PanelToggle | undefined
}) {
  const { deleted, chatId } = useShownAgentChat(agent)
  const hasSetup = isWholeAgent(agent) && !deleted
  const hasMenu = panel !== undefined || hasSetup || mayDo(agent, "delete")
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
        <PauseOrResume agent={agent} />
        {mayDo(agent, "run") ? <RunNowButton agent={agent} /> : null}
        {hasMenu ? (
          <AgentMenu agent={agent} waiting={panel?.count ?? 0}>
            {panel === undefined ? null : <PanelItem panel={panel} />}
            {chatId == null ? null : <ChatThreadsItem chatId={chatId} />}
            {hasSetup ? (
              <DropdownMenuLinkItem
                render={
                  <Link
                    to="/agents/custom/$customAgentId/setup"
                    params={{ customAgentId: agent.id }}
                  />
                }
              >
                <SlidersHorizontalIcon aria-hidden="true" />
                Setup
              </DropdownMenuLinkItem>
            ) : null}
          </AgentMenu>
        ) : chatId == null ? null : (
          <ChatThreadsButton chatId={chatId} />
        )}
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
        <div className="flex min-h-full flex-col empty:hidden">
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
        </div>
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
