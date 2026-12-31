import type { Ref } from "react"
import { ArrowLeftIcon } from "lucide-react"

import { ThreadSlot } from "@/chat/thread/open-thread"
import type { useThreadChat } from "@/chat/thread/thread-chat"
import { Button } from "@/components/ui/button"

export function ThreadInCard({
  thread: { chatId, missing },
  home,
  back,
  headingId,
  headingRef,
}: {
  thread: ReturnType<typeof useThreadChat>
  home: HTMLElement
  back: { label: string; onBack: () => void }
  headingId: string
  headingRef: Ref<HTMLHeadingElement>
}) {
  if (chatId !== undefined) return <ThreadSlot home={home} />
  return (
    <>
      <header className="flex h-header flex-none items-center gap-2 px-3 narrow:h-header-phone">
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
