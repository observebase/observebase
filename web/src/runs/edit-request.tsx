import { useId, useState, type SubmitEvent } from "react"

import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { defaultDelivery, deliveryGate, ungated } from "@/conversation/delivery"
import type { Subject } from "@/conversation/send-plan"
import { noModelText } from "@/lib/copy"
import {
  describeSubmitError,
  useAgentInfo,
  useCreateObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { editedRunPlan, type EditedRun } from "./edit-request-model"

export type RequestEdit = {
  chatId: string
  subject: Subject | null
  disabled: boolean
  onSent: (request: ObservebaseRequest) => void
}

const cannotRunText = `${noModelText}, so the agent cannot run the edited request.`

export function EditRequestForm({
  run,
  prompt,
  edit,
  onDone,
}: {
  run: EditedRun
  prompt: string
  edit: RequestEdit
  onDone: () => void
}) {
  const [text, setText] = useState(prompt)
  const [problem, setProblem] = useState<string | null>(null)
  const [clientId] = useState(() => crypto.randomUUID())
  const create = useCreateObservebaseRequest()
  const agent = useAgentInfo()
  const fieldId = useId()
  const hintId = useId()
  const problemId = useId()
  const place = { kind: "chat" as const, chatId: edit.chatId }
  const gate = deliveryGate(
    { ...ungated, agentAvailable: agent.data?.available },
    defaultDelivery(place, "")
  )
  const noModel = gate.kind === "no-model"
  const blocked = noModel || edit.disabled || create.isPending

  async function send(event: SubmitEvent) {
    event.preventDefault()
    if (blocked) return
    setProblem(null)
    const plan = editedRunPlan(run, text, edit.chatId, edit.subject, clientId)
    if ("error" in plan) {
      setProblem(plan.error)
      return
    }
    if (plan.via !== "chat.turn") return
    try {
      const request = await create.mutateAsync(plan.input)
      edit.onSent(request)
      onDone()
    } catch (cause) {
      setProblem(describeSubmitError(cause).message)
    }
  }

  const describedBy =
    [
      noModel || edit.disabled ? hintId : null,
      problem === null ? null : problemId,
    ]
      .filter((id) => id !== null)
      .join(" ") || undefined

  return (
    <form
      onSubmit={(event) => void send(event)}
      onKeyDown={(event) => {
        if (event.key === "Escape") onDone()
      }}
      className="flex flex-col gap-2"
    >
      <Label htmlFor={fieldId} className="text-xs text-muted-foreground">
        Edit the request. It runs as a new run in this chat; this one stays as
        it is.
      </Label>
      <Textarea
        id={fieldId}
        autoFocus
        value={text}
        maxLength={4000}
        aria-invalid={problem !== null || undefined}
        aria-describedby={describedBy}
        onChange={(event) => {
          setText(event.target.value)
          setProblem(null)
        }}
        onKeyDown={(event) => {
          if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
            event.preventDefault()
            event.currentTarget.form?.requestSubmit()
          }
        }}
      />
      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="submit"
          size="sm"
          disabled={blocked}
          focusableWhenDisabled
          aria-busy={create.isPending || undefined}
        >
          {create.isPending ? "Sending" : "Send as a new run"}
        </Button>
        <Button type="button" variant="ghost" size="sm" onClick={onDone}>
          Cancel
        </Button>
      </div>
      {noModel || edit.disabled ? (
        <p id={hintId} className="text-xs text-muted-foreground">
          {noModel
            ? cannotRunText
            : "Wait for the run in progress to end, or stop it, then send."}
        </p>
      ) : null}
      {problem === null ? null : (
        <p id={problemId} role="alert" className="text-xs text-destructive">
          {problem}
        </p>
      )}
    </form>
  )
}
