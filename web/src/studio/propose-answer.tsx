import { useId, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"
import { FileCheckIcon, FilePlusIcon, LockIcon } from "lucide-react"

import { AnswerMarkdown } from "@/answers/answer-markdown"
import { api } from "@/api/client"
import { problemText, unwrap } from "@/api/errors"
import { chatQuery } from "@/chat/chats-queries"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button, buttonVariants } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { foldersQuery } from "@/folders/queries"
import { cn } from "@/lib/utils"
import {
  observationQuery,
  refetchObservation,
  type Block,
} from "@/observations/queries"
import type { ObservebaseRequest } from "@/observebase/queries"

import { customAgentQuery, isWholeAgent } from "./queries"
import { useShownObservation } from "./shown-observation"
import { customAgentLink } from "./state"

type Finding = NonNullable<ObservebaseRequest["finding"]>

const label = "Propose to observation"
const actionClass = "min-w-7 shrink text-muted-foreground hover:text-foreground"

const proposeProblems = {
  codes: {
    no_answer: "This run has no answer to propose.",
    observation_full:
      "The agent's observation is full. Someone who can edit it has to remove a block first.",
    restricted_answer:
      "This answer comes from data only Admins can read, so it can only go to an observation in a folder only Admins can read.",
    forbidden_role:
      "You need Comment access to the agent's observation to propose an answer.",
    forbidden: "Only the person who asked can propose this answer.",
  },
  notFound:
    "The agent's observation or this answer is no longer available to you.",
  fallback: "The answer could not be proposed. Try again.",
}

function usePropose(runId: string, observationId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .POST("/runs/{id}/proposal", { params: { path: { id: runId } } })
        .then(unwrap),
    onSuccess: () => refetchObservation(queryClient, observationId),
  })
}

function useProposal(chatId: string, request: ObservebaseRequest) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const finding = request.finding ?? null
  const agentId = request.scope?.custom_agent?.id ?? ""
  const chat = useQuery(chatQuery(chatId)).data?.chat
  const ownAnswer =
    finding !== null &&
    request.chat_id !== null &&
    request.requested_by.id === principal.id &&
    chat?.visibility === "private" &&
    chat.subject.kind === "agent" &&
    chat.subject.id === agentId
  const agent = useQuery({
    ...customAgentQuery(agentId),
    enabled: ownAnswer,
  }).data
  const observationId =
    agent !== undefined && isWholeAgent(agent) && agent.deleted_at === undefined
      ? agent.observation_id
      : null
  const page = useQuery({
    ...observationQuery(observationId ?? ""),
    enabled: ownAnswer && observationId !== null,
  }).data
  const restricted = finding?.restricted === true
  const folders = useQuery({
    ...foldersQuery(),
    enabled: ownAnswer && restricted,
  }).data
  if (
    !ownAnswer ||
    agent === undefined ||
    observationId === null ||
    page === undefined
  ) {
    return null
  }
  const block = page.observation.blocks?.find(
    ({ kind, run_id }) => kind === "run" && run_id === request.id
  )
  const takesAnswer =
    page.permissions.comment &&
    finding.observation_id !== observationId &&
    (!restricted ||
      folders?.find(({ id }) => id === page.observation.folder_id)
        ?.admins_only === true)
  if (block === undefined && !takesAnswer) return null
  return { agent, observationId, finding, block }
}

function ProposeForm({
  runId,
  agentName,
  observationId,
  finding,
  onClose,
}: {
  runId: string
  agentName: string
  observationId: string
  finding: Finding
  onClose: () => void
}) {
  const findingId = useId()
  const propose = usePropose(runId, observationId)
  return (
    <>
      <DialogHeader>
        <DialogTitle>{label}</DialogTitle>
        <DialogDescription className="wrap-anywhere">
          {agentName} will read this in later runs, once someone who can edit
          its observation keeps it.
        </DialogDescription>
      </DialogHeader>
      <div role="group" aria-labelledby={findingId}>
        <div id={findingId} className="mb-1.5 text-13 font-medium">
          Finding
        </div>
        <div className="max-h-[40vh] overflow-y-auto rounded-control border px-3 py-2.5 leading-normal">
          <p className="mb-2 font-medium wrap-anywhere">{finding.title}</p>
          <AnswerMarkdown markdown={finding.markdown} agent />
        </div>
      </div>
      <p className="flex gap-2 text-13 text-muted-foreground">
        <LockIcon aria-hidden="true" className="mt-0.5 size-3.5 flex-none" />
        <span>
          This shares the answer, its evidence, your name and which tools the
          run used: with editors of the observation now, and with everyone who
          can view it once it is kept. Your question and the rest of your chat
          stay private.
        </span>
      </p>
      {propose.isError ? (
        <Alert variant="destructive">
          <AlertDescription>
            {problemText(propose.error, proposeProblems)}
          </AlertDescription>
        </Alert>
      ) : null}
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>
          Cancel
        </Button>
        <Button
          type="button"
          focusableWhenDisabled
          disabled={propose.isPending}
          aria-busy={propose.isPending}
          onClick={() => propose.mutate(undefined, { onSuccess: onClose })}
        >
          Propose
        </Button>
      </DialogFooter>
    </>
  )
}

function proposedText(block: Block): string {
  return block.state === "requested"
    ? "Proposed to observation"
    : "Kept in observation"
}

export default function ProposeAnswer({
  chatId,
  request,
}: {
  chatId: string
  request: ObservebaseRequest
}) {
  const proposal = useProposal(chatId, request)
  const showObservation = useShownObservation((state) => state.show)
  const action = useRef<HTMLElement | null>(null)
  const [open, setOpen] = useState(false)
  if (proposal === null) return null
  const { agent, observationId, finding, block } = proposal
  const holdAction = (element: HTMLElement | null) => {
    action.current = element
  }
  return (
    <>
      {block === undefined ? (
        <Button
          ref={holdAction}
          type="button"
          variant="ghost"
          size="sm"
          title={label}
          className={actionClass}
          onClick={() => setOpen(true)}
        >
          <FilePlusIcon aria-hidden="true" />
          <span className="truncate">{label}</span>
        </Button>
      ) : (
        <Link
          ref={holdAction}
          {...customAgentLink(agent.id)}
          search={true}
          title={proposedText(block)}
          className={cn(
            buttonVariants({ variant: "ghost", size: "sm" }),
            actionClass
          )}
          onClick={() => showObservation(agent.id)}
        >
          <FileCheckIcon aria-hidden="true" />
          <span className="truncate">{proposedText(block)}</span>
        </Link>
      )}
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent finalFocus={action} className="sm:max-w-lg">
          <ProposeForm
            runId={request.id}
            agentName={agent.name}
            observationId={observationId}
            finding={finding}
            onClose={() => setOpen(false)}
          />
        </DialogContent>
      </Dialog>
    </>
  )
}
