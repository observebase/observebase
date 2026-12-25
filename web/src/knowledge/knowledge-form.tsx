import { useId, useRef, useState, type SubmitEvent } from "react"
import { LoaderCircleIcon } from "lucide-react"

import { problemText } from "@/api/errors"
import { useDiscardGuard } from "@/components/discard-guard"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import {
  FieldError,
  focusFirstInvalid,
  invalidProps,
} from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Textarea } from "@/components/ui/textarea"
import { cleanText } from "@/lib/user-text"

import {
  changedFields,
  contentOf,
  draftErrors,
  draftOf,
  kindText,
  knowledgeKinds,
  type DraftErrors,
  type KnowledgeDraft,
} from "./entry"
import { knowledgeProblems, type KnowledgeContent } from "./queries"

type Props<Saved> = {
  start: KnowledgeContent
  suggesting: boolean
  submitLabel: string
  submit: (content: KnowledgeContent, summary: string) => Promise<Saved>
  onSaved: (saved: Saved) => void
  onCancel: () => void
}

const noErrors: DraftErrors = {
  title: null,
  services: null,
  body: null,
  summary: null,
}

const kindHints = {
  runbook: "Steps to follow when something happens",
  lesson: "Something learned that is worth knowing next time",
}

export function KnowledgeForm<Saved>({
  start,
  suggesting,
  submitLabel,
  submit,
  onSaved,
  onCancel,
}: Props<Saved>) {
  const id = useId()
  const form = useRef<HTMLFormElement>(null)
  const [draft, setDraft] = useState<KnowledgeDraft>(() => draftOf(start))
  const [tried, setTried] = useState(false)
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const changed = changedFields(start, contentOf(draft)).length > 0
  const guard = useDiscardGuard({
    unsaved: changed || draft.summary !== "",
    title: "Discard what you wrote?",
  })
  const errors = tried ? draftErrors(draft) : noErrors

  function change(patch: Partial<KnowledgeDraft>) {
    setDraft((current) => ({ ...current, ...patch }))
  }

  function send(event: SubmitEvent) {
    event.preventDefault()
    if (busy) return
    setTried(true)
    setProblem(null)
    if (Object.values(draftErrors(draft)).some((error) => error !== null)) {
      focusFirstInvalid(form.current)
      return
    }
    if (!changed) {
      setProblem("Nothing changed yet.")
      return
    }
    setBusy(true)
    submit(contentOf(draft), cleanText(draft.summary)).then(
      (saved) => guard.leave(() => onSaved(saved)),
      (error: unknown) => {
        setBusy(false)
        setProblem(problemText(error, knowledgeProblems))
      }
    )
  }

  return (
    <form
      ref={form}
      noValidate
      onSubmit={send}
      className="mx-auto flex w-full max-w-[860px] flex-col gap-5"
    >
      <div className="flex flex-col gap-2">
        <Label id={`${id}-kind`}>Kind</Label>
        <RadioGroup
          aria-labelledby={`${id}-kind`}
          value={draft.kind}
          disabled={busy}
          onValueChange={(next) => {
            const kind = knowledgeKinds.find((known) => known === next)
            if (kind !== undefined) change({ kind })
          }}
        >
          {knowledgeKinds.map((kind) => (
            <label
              key={kind}
              className="flex items-center gap-2 text-13 narrow:min-h-11"
            >
              <RadioGroupItem value={kind} />
              <span>
                <span className="font-medium">{kindText[kind]}</span>
                <span className="block text-xs text-muted-foreground">
                  {kindHints[kind]}
                </span>
              </span>
            </label>
          ))}
        </RadioGroup>
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-title`}>Title</Label>
        <Input
          id={`${id}-title`}
          value={draft.title}
          disabled={busy}
          autoComplete="off"
          onChange={(event) => change({ title: event.target.value })}
          {...invalidProps(`${id}-title-error`, errors.title)}
        />
        {errors.title === null ? null : (
          <FieldError id={`${id}-title-error`}>{errors.title}</FieldError>
        )}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-services`}>Services (optional)</Label>
        <Input
          id={`${id}-services`}
          value={draft.services}
          disabled={busy}
          autoComplete="off"
          placeholder="checkout, payments"
          onChange={(event) => change({ services: event.target.value })}
          {...invalidProps(`${id}-services-error`, errors.services)}
        />
        {errors.services === null ? (
          <p className="text-xs text-muted-foreground">
            Separate names with commas. An agent gets this entry when its
            question names one of them.
          </p>
        ) : (
          <FieldError id={`${id}-services-error`}>{errors.services}</FieldError>
        )}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={`${id}-body`}>Text</Label>
        <Textarea
          id={`${id}-body`}
          value={draft.body}
          disabled={busy}
          className="min-h-72"
          onChange={(event) => change({ body: event.target.value })}
          {...invalidProps(`${id}-body-error`, errors.body)}
        />
        {errors.body === null ? (
          <p className="text-xs text-muted-foreground">Markdown works here.</p>
        ) : (
          <FieldError id={`${id}-body-error`}>{errors.body}</FieldError>
        )}
      </div>
      {suggesting ? (
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${id}-summary`}>Reason (optional)</Label>
          <Input
            id={`${id}-summary`}
            value={draft.summary}
            disabled={busy}
            autoComplete="off"
            placeholder="Shown to the person who reviews it"
            onChange={(event) => change({ summary: event.target.value })}
            {...invalidProps(`${id}-summary-error`, errors.summary)}
          />
          {errors.summary === null ? null : (
            <FieldError id={`${id}-summary-error`}>{errors.summary}</FieldError>
          )}
        </div>
      ) : null}
      {problem === null ? null : (
        <Alert variant="destructive">
          <AlertDescription>{problem}</AlertDescription>
        </Alert>
      )}
      <div className="flex gap-2">
        <Button
          type="submit"
          disabled={busy}
          focusableWhenDisabled
          aria-busy={busy}
        >
          {busy ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="motion-safe:animate-spin"
            />
          ) : null}
          {submitLabel}
        </Button>
        <Button
          type="button"
          variant="outline"
          disabled={busy}
          onClick={() => guard.confirm(onCancel)}
        >
          Cancel
        </Button>
      </div>
      {guard.dialog}
    </form>
  )
}
