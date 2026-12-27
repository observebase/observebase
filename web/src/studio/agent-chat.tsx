import { useQuery } from "@tanstack/react-query"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { ConversationBody, type AskedAbout } from "@/chat/conversation-body"
import { ChatThreadsButton } from "@/chat/thread/threads-button"
import { LoadProblem } from "@/components/load-problem"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import type { FeedKeeper } from "@/lib/feed-place"
import { TopRowActions } from "@/shell/top-row-actions"

import {
  customAgentProblems,
  isWholeAgent,
  ownAgentChatQuery,
  useResumeCustomAgent,
  type CustomAgent,
  type CustomAgentSummary,
} from "./queries"
import { mayDo, restingText } from "./state"

function RestingNote({
  agent,
  text,
}: {
  agent: CustomAgentSummary
  text: string
}) {
  const resume = useResumeCustomAgent()
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 rounded-card border px-3.5 py-3">
      <div className="min-w-0 flex-[1_1_16rem]">
        <p className="text-13 font-medium">
          {agent.name} {text}
        </p>
        <p className="text-13 text-muted-foreground">
          It does not wake or answer until someone resumes it. You can still
          read this chat.
        </p>
      </div>
      {mayDo(agent, "resume") ? (
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={resume.isPending}
          onClick={() =>
            resume.mutate(agent.id, {
              onError: (error) =>
                toast.error(problemText(error, customAgentProblems)),
            })
          }
        >
          Resume
        </Button>
      ) : null}
    </div>
  )
}

export function AgentChat({
  agent,
  message,
  about,
  openThreadId,
  place,
}: {
  agent: CustomAgent | CustomAgentSummary
  message?: string | undefined
  about: AskedAbout
  openThreadId?: string | undefined
  place?: FeedKeeper | undefined
}) {
  const whole = isWholeAgent(agent)
  const deleted = whole && agent.deleted_at !== undefined
  const opened = useQuery({ ...ownAgentChatQuery(agent.id), enabled: !deleted })
  if (!deleted && opened.data === undefined) {
    return opened.isError ? (
      <LoadProblem
        title={couldNotLoad("your chat with this agent")}
        detail={loadProblemText(opened.error)}
        retrying={opened.isFetching}
        onRetry={() => void opened.refetch()}
      />
    ) : (
      <Skeleton aria-busy="true" className="h-32 rounded-card" />
    )
  }
  const chatId = deleted ? agent.chat_id : opened.data
  if (chatId == null) return null
  const resting = restingText[agent.state]
  return (
    <>
      <TopRowActions>
        <ChatThreadsButton chatId={chatId} className="-order-1" />
      </TopRowActions>
      <ConversationBody
        key={chatId}
        chatId={chatId}
        size="page"
        asks={agent.may_ask === true}
        insteadOfBox={
          deleted || resting === undefined ? undefined : (
            <RestingNote agent={agent} text={resting} />
          )
        }
        opensIn={{ kind: "agent", customAgentId: agent.id }}
        highlight={openThreadId ?? message}
        bring={message}
        about={about}
        openThreadId={openThreadId}
        place={place}
        emptyText={
          whole
            ? "It has not run yet."
            : "Its runs and setup are open only to people who can view its observation."
        }
      />
    </>
  )
}
