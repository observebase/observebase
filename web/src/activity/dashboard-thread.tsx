import type { Ref } from "react"
import { useQuery } from "@tanstack/react-query"
import { ArrowLeftIcon } from "lucide-react"

import { ThreadView } from "@/chat/thread/thread-view"
import { cardQuery } from "@/comments/thread-link-card"
import { Button } from "@/components/ui/button"

export type DashboardThread = {
  chatId: string | undefined
  missing: boolean
}

export function useDashboardThread(
  threadId: string | undefined,
  knownChatId: string | undefined
): DashboardThread {
  const card = useQuery({
    ...cardQuery("thread", threadId ?? ""),
    enabled: threadId !== undefined && knownChatId === undefined,
  })
  const chatId =
    knownChatId ?? card.data?.links.find((link) => link.kind === "chat")?.id
  return {
    chatId,
    missing: chatId === undefined && (card.isError || card.isSuccess),
  }
}

export function ThreadInCard({
  thread: { chatId, missing },
  threadId,
  dashboardTitle,
  back,
  headingId,
  headingRef,
}: {
  thread: DashboardThread
  threadId: string
  dashboardTitle: string
  back: { label: string; onBack: () => void }
  headingId: string
  headingRef: Ref<HTMLHeadingElement>
}) {
  if (chatId !== undefined) {
    return (
      <ThreadView
        key={threadId}
        chatId={chatId}
        threadId={threadId}
        placement="pane"
        place={{ kind: "chat", chatId, threadId }}
        parentLabel={dashboardTitle}
        back={back}
        headingId={headingId}
        headingRef={headingRef}
      />
    )
  }
  return (
    <>
      <header className="flex min-h-[50px] flex-none items-center gap-2 border-b px-3">
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={back.label}
          title={back.label}
          onClick={back.onBack}
        >
          <ArrowLeftIcon aria-hidden="true" />
        </Button>
        <h2
          id={headingId}
          ref={headingRef}
          tabIndex={-1}
          className="text-sm font-semibold outline-none"
        >
          Thread
        </h2>
      </header>
      {missing ? (
        <p className="px-5 py-3 text-13 text-muted-foreground">
          This thread is not there, or you cannot see it.
        </p>
      ) : null}
    </>
  )
}
