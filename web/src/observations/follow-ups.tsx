import { useId, useState, type SubmitEvent } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { api } from "@/api/client"
import { loadProblemText, problemText, unwrap } from "@/api/errors"
import { observationKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { LoadProblem } from "@/components/load-problem"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"
import { OwnerPicker } from "@/services/owner-picker"

type Schemas = components["schemas"]
type FollowUp = Schemas["FollowUp"]
type Write =
  | { add: Schemas["AddFollowUpRequest"] }
  | { id: string; change: Schemas["ChangeFollowUpRequest"] }
  | { remove: string }

const maxTitleLength = 200
const maxFollowUps = 50
const problems = { notFound: "This follow-up no longer exists." }

function useFollowUpWrite(id: string) {
  const queryClient = useQueryClient()
  const route = "/observations/{id}/follow-ups/{follow_up_id}"
  return useMutation({
    mutationFn: async (write: Write) => {
      if ("add" in write) {
        await api
          .POST("/observations/{id}/follow-ups", {
            params: { path: { id } },
            body: write.add,
          })
          .then(unwrap)
      } else if ("change" in write) {
        await api
          .PATCH(route, {
            params: { path: { id, follow_up_id: write.id } },
            body: write.change,
          })
          .then(unwrap)
      } else {
        await api
          .DELETE(route, {
            params: { path: { id, follow_up_id: write.remove } },
          })
          .then(unwrap)
      }
    },
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: observationKeys.followUps(id),
      }),
  })
}

export function FollowUps({
  observationId,
  canEdit,
}: {
  observationId: string
  canEdit: boolean
}) {
  const headingId = useId()
  const [editing, setEditing] = useState<string | null>(null)
  const query = useQuery({
    queryKey: observationKeys.followUps(observationId),
    queryFn: ({ signal }) =>
      api
        .GET("/observations/{id}/follow-ups", {
          params: { path: { id: observationId } },
          signal,
        })
        .then(unwrap),
  })
  if (query.data === undefined) {
    return query.isError ? (
      <LoadProblem
        title={couldNotLoad("the follow-ups")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : null
  }
  const followUps = query.data.follow_ups
  if (followUps.length === 0 && !canEdit) return null
  const close = () => setEditing(null)
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-3">
      <h2 id={headingId} className="text-[15px] font-semibold">
        Follow-ups
      </h2>
      {followUps.length === 0 ? null : (
        <ul className="flex flex-col divide-y">
          {followUps.map((followUp) => (
            <li key={followUp.id} className="py-2">
              {editing === followUp.id ? (
                <FollowUpForm
                  observationId={observationId}
                  followUp={followUp}
                  onClose={close}
                />
              ) : (
                <FollowUpRow
                  observationId={observationId}
                  followUp={followUp}
                  canEdit={canEdit}
                  onEdit={() => setEditing(followUp.id)}
                />
              )}
            </li>
          ))}
        </ul>
      )}
      {!canEdit ? null : editing === "new" ? (
        <FollowUpForm observationId={observationId} onClose={close} />
      ) : (
        <Button
          variant="outline"
          size="sm"
          className="self-start narrow:min-h-11"
          disabled={followUps.length >= maxFollowUps}
          onClick={() => setEditing("new")}
        >
          <PlusIcon aria-hidden="true" />
          Add follow-up
        </Button>
      )}
    </section>
  )
}

function FollowUpRow({
  observationId,
  followUp,
  canEdit,
  onEdit,
}: {
  observationId: string
  followUp: FollowUp
  canEdit: boolean
  onEdit: () => void
}) {
  const write = useFollowUpWrite(observationId)
  const done = followUp.done_at !== null
  return (
    <div className="flex min-h-8 items-center gap-3 text-13 narrow:min-h-11">
      <Checkbox
        aria-label={`Done: ${followUp.title}`}
        checked={done}
        disabled={!canEdit || write.isPending}
        onCheckedChange={(next) =>
          write.mutate(
            { id: followUp.id, change: { done: next } },
            { onError: (error) => toast.error(problemText(error, problems)) }
          )
        }
      />
      <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-3">
        <span
          className={cn(
            "wrap-anywhere",
            done && "text-muted-foreground line-through"
          )}
        >
          {followUp.title}
        </span>
        <span className="text-xs wrap-anywhere text-muted-foreground">
          {followUp.owner?.name ?? "No owner"}
        </span>
      </div>
      {canEdit ? (
        <Button
          variant="ghost"
          size="sm"
          className="narrow:min-h-11"
          aria-label={`Edit ${followUp.title}`}
          onClick={onEdit}
        >
          Edit
        </Button>
      ) : null}
    </div>
  )
}

function FollowUpForm({
  observationId,
  followUp,
  onClose,
}: {
  observationId: string
  followUp?: FollowUp
  onClose: () => void
}) {
  const ids = useId()
  const write = useFollowUpWrite(observationId)
  const [opened] = useState(followUp)
  const [title, setTitle] = useState(followUp?.title ?? "")
  const [owner, setOwner] = useState(followUp?.owner ?? null)

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (write.isPending || title.trim() === "") return
    const body = {
      title: title.trim(),
      owner: owner === null ? null : { kind: owner.kind, id: owner.id },
    }
    if (opened === undefined) {
      write.mutate({ add: body }, { onSuccess: onClose })
      return
    }
    const change = {
      ...(body.title === opened.title ? {} : { title: body.title }),
      ...(owner?.id === opened.owner?.id ? {} : { owner: body.owner }),
    }
    if (Object.keys(change).length === 0) onClose()
    else write.mutate({ id: opened.id, change }, { onSuccess: onClose })
  }

  return (
    <form className="grid max-w-xl gap-3" onSubmit={submit} noValidate>
      <div className="grid gap-2">
        <Label htmlFor={`${ids}-title`}>What is left to do</Label>
        <Input
          id={`${ids}-title`}
          autoComplete="off"
          autoFocus
          maxLength={maxTitleLength}
          value={title}
          readOnly={write.isPending}
          onChange={(event) => setTitle(event.target.value)}
        />
      </div>
      <div className="grid gap-2">
        <Label htmlFor={`${ids}-owner`}>Owner</Label>
        <OwnerPicker
          id={`${ids}-owner`}
          value={owner}
          onChange={setOwner}
          disabled={write.isPending}
        />
      </div>
      {write.isError ? (
        <Alert variant="destructive">
          <AlertDescription>
            {problemText(write.error, problems)}
          </AlertDescription>
        </Alert>
      ) : null}
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          size="sm"
          className="narrow:min-h-11"
          disabled={write.isPending || title.trim() === ""}
        >
          {followUp === undefined ? "Add" : "Save"}
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="narrow:min-h-11"
          disabled={write.isPending}
          onClick={onClose}
        >
          Cancel
        </Button>
        {followUp === undefined ? null : (
          <Button
            type="button"
            variant="destructive"
            size="sm"
            className="ml-auto narrow:min-h-11"
            disabled={write.isPending}
            onClick={() =>
              write.mutate({ remove: followUp.id }, { onSuccess: onClose })
            }
          >
            Delete
          </Button>
        )}
      </div>
    </form>
  )
}
