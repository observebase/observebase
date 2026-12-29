import type { ReactNode } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { ArrowLeftIcon, Maximize2Icon } from "lucide-react"

import { chatKeys } from "@/api/keys"
import { Button } from "@/components/ui/button"
import { useDocumentTitle } from "@/lib/document-title"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import type { ObservebaseRequest } from "@/observebase/queries"
import { StepRerunButton } from "@/observebase/request-actions"
import { TopRowActions } from "@/shell/top-row-actions"
import { TopRowLead } from "@/shell/top-row-lead"
import { useFoldSidebar } from "@/shell/use-fold-sidebar"
import {
  TopRowTitle,
  topRowCrumbClass,
  topRowTitleClass,
} from "@/shell/top-row-title"

import { useChat } from "../chats-queries"
import { useThreadPlacement } from "../thread/thread-placement"
import { rerunWindow } from "./run-trace-model"
import { TraceFrame } from "./trace-frame"
import { useGivesWayToThread, useHoldTraceWhileOpen } from "./trace-holder"
import { useCloseRun, useOpenRun, useRunPageView } from "./use-open-run"
import { useRunBody } from "./use-run-body"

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

export function RunPanel({
  chatId,
  runId,
  besideThread = false,
  page = false,
}: {
  chatId: string
  runId: string
  besideThread?: boolean
  page?: boolean
}) {
  const narrow = useNarrow()
  const { request, description, body } = useRunBody(runId)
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
  return (
    <RunBesideChat
      chatId={chatId}
      runId={runId}
      besideThread={besideThread}
      request={request}
      description={description}
      body={body}
    />
  )
}

function RunBesideChat({
  chatId,
  runId,
  besideThread,
  request,
  description,
  body,
}: {
  chatId: string
  runId: string
  besideThread: boolean
  request: ObservebaseRequest | undefined
  description: string | undefined
  body: ReactNode
}) {
  const narrow = useNarrow()
  const close = useCloseRun()
  const view = useRunPageView()
  const place = useThreadPlacement({ inPlace: true, besideThread }).trace
  useHoldTraceWhileOpen(close)
  const givesWay = useGivesWayToThread(place)
  useFoldSidebar(!givesWay && place.beside && place.foldsSidebar)
  if (givesWay) return null
  return (
    <TraceFrame
      id={runId}
      from="from chat"
      place={place}
      stacked={narrow ? "screen" : place.beside ? "beside" : "container"}
      description={description}
      controls={
        <>
          {request === undefined ? null : (
            <RunHeaderActions chatId={chatId} request={request} />
          )}
          {narrow ? null : (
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
          )}
        </>
      }
      onClose={close}
    >
      {body}
    </TraceFrame>
  )
}
