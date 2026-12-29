import { useId } from "react"
import { toast } from "sonner"

import { RelativeTime } from "@/components/relative-time"
import { Checkbox } from "@/components/ui/checkbox"
import { Label } from "@/components/ui/label"

import { providerProblemText } from "./provider-problems"
import { useSetHiddenModels, type FetchedModelList } from "./queries"

type Props = {
  target: string
  list: FetchedModelList
  typed: readonly string[]
}

export function FetchedModels({ target, list, typed }: Props) {
  const headingId = useId()
  const setHidden = useSetHiddenModels()
  const hiddenCount = list.models.filter((model) => model.hidden).length

  function toggle(id: string, label: string, shown: boolean) {
    const next = shown
      ? list.hidden.filter((hiddenId) => hiddenId !== id)
      : [...list.hidden, id]
    setHidden.mutate(
      { target, models: next },
      {
        onSuccess: () =>
          toast.success(
            shown
              ? `${label} is offered in the picker`
              : `${label} is hidden from the picker`
          ),
        onError: (error) => toast.error(providerProblemText(error)),
      }
    )
  }

  const typedIds = new Set(typed)

  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <p className="text-xs text-muted-foreground" id={headingId}>
        {list.fetched_at === null ? (
          "No model list fetched yet."
        ) : (
          <>
            {list.models.length} {list.models.length === 1 ? "model" : "models"}{" "}
            fetched <RelativeTime iso={list.fetched_at} />
            {hiddenCount === 0 ? "" : `, ${hiddenCount} hidden`}.
          </>
        )}
      </p>
      {list.error === null ? null : (
        <p role="alert" className="text-xs wrap-anywhere text-destructive">
          The last fetch failed: {list.error.message}.
          {list.fetched_at === null ? "" : " The earlier list is kept."}
        </p>
      )}
      {list.models.length === 0 ? null : (
        <ul
          aria-labelledby={headingId}
          className="max-h-56 divide-y overflow-y-auto rounded-control border"
        >
          {list.models.map((model) => (
            <FetchedModelRow
              key={model.id}
              id={model.id}
              label={model.label}
              shown={!model.hidden}
              always={typedIds.has(model.id)}
              disabled={setHidden.isPending}
              onChange={(shown) => toggle(model.id, model.label, shown)}
            />
          ))}
        </ul>
      )}
    </div>
  )
}

function FetchedModelRow({
  id,
  label,
  shown,
  always,
  disabled,
  onChange,
}: {
  id: string
  label: string
  shown: boolean
  always: boolean
  disabled: boolean
  onChange: (shown: boolean) => void
}) {
  const inputId = useId()
  return (
    <li className="flex items-center gap-2 px-2.5 py-1.5">
      <Checkbox
        id={inputId}
        checked={always || shown}
        disabled={always || disabled}
        onCheckedChange={(checked) => onChange(checked)}
      />
      <Label
        htmlFor={inputId}
        className="min-w-0 flex-1 flex-wrap gap-x-2 text-13 font-normal"
      >
        <span className="wrap-anywhere">{label}</span>
        {label === id ? null : (
          <span className="font-mono text-xs wrap-anywhere text-muted-foreground">
            {id}
          </span>
        )}
        {always ? (
          <span className="text-xs text-muted-foreground">Always offered</span>
        ) : null}
      </Label>
    </li>
  )
}
