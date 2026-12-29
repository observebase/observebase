import { useId, useRef, useState, type SubmitEvent, type Ref } from "react"
import { useQuery } from "@tanstack/react-query"

import { Checkbox } from "@/components/ui/checkbox"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import {
  FieldError,
  focusFirstInvalid,
  invalidProps,
} from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { languageReference } from "@/datasources/sources"
import { labelValuesQuery } from "@/panel-editor/queries"

import { hasQueryText, type TraceFormSearch, type TraceSearch } from "./search"
import { minExceedsMax, parseDuration } from "./search-query"
import { queryLabel, traceFilterLabels } from "./trace-filters"

const durationProblem = "Use a number and a unit, like 250ms or 1.5s."
const orderProblem = "Max must not be shorter than min."
const maxNameLength = 200
const anyServiceText = "Any service"
const anySpanText = "Any span name"
const maxQueryLength = 8000

function optional(text: string): string | undefined {
  const trimmed = text.trim()
  return trimmed === "" ? undefined : trimmed
}

function durationInvalid(text: string): boolean {
  const trimmed = text.trim()
  return trimmed !== "" && parseDuration(trimmed) === null
}

type DurationProblems = { min: string | null; max: string | null }

const noDurationProblems: DurationProblems = { min: null, max: null }

function maxDurationProblem(min: string, max: string): string | null {
  if (durationInvalid(max)) return durationProblem
  return minExceedsMax(min, max) ? orderProblem : null
}

function durationProblems(min: string, max: string): DurationProblems {
  return {
    min: durationInvalid(min) ? durationProblem : null,
    max: maxDurationProblem(min, max),
  }
}

function TextField({
  ref,
  id,
  label,
  value,
  onChange,
  placeholder,
  problem,
  disabled,
}: {
  ref?: Ref<HTMLInputElement> | undefined
  id: string
  label: string
  value: string
  onChange: (value: string) => void
  placeholder?: string | undefined
  problem?: string | null | undefined
  disabled?: boolean | undefined
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id} className="text-13">
        {label}
      </Label>
      <Input
        ref={ref}
        id={id}
        value={value}
        placeholder={placeholder}
        maxLength={maxNameLength}
        disabled={disabled}
        {...invalidProps(`${id}-problem`, problem ?? null)}
        onChange={(event) => onChange(event.target.value)}
      />
      {problem ? <FieldError id={`${id}-problem`}>{problem}</FieldError> : null}
    </div>
  )
}

const typedReasons = new Set<string>([
  "input-change",
  "input-paste",
  "input-clear",
  "clear-press",
])

function ServiceCombobox({
  ref,
  id,
  value,
  onChange,
  uid,
  type,
  disabled,
}: {
  ref?: Ref<HTMLInputElement> | undefined
  id: string
  value: string
  onChange: (value: string) => void
  uid: string
  type: string
  disabled: boolean
}) {
  const services = useQuery(
    type === "jaeger"
      ? labelValuesQuery(uid, "service", {})
      : labelValuesQuery(uid, "ServiceName", { table: "otel_traces" })
  )
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id} className="text-13">
        {traceFilterLabels.service}
      </Label>
      <Combobox<string>
        items={services.data?.values ?? []}
        value={value === "" ? null : value}
        inputValue={value}
        disabled={disabled}
        onInputValueChange={(next, details) => {
          if (typedReasons.has(details.reason)) onChange(next)
        }}
        onValueChange={(item) => onChange(item ?? "")}
      >
        <ComboboxInput
          ref={ref}
          id={id}
          maxLength={maxNameLength}
          disabled={disabled}
          placeholder={anyServiceText}
          showClear
          clearLabel={`Clear ${traceFilterLabels.service.toLowerCase()}`}
          className="w-full"
        />
        <ComboboxContent>
          <ComboboxEmpty>No suggestions</ComboboxEmpty>
          <ComboboxList>
            {(item: string) => (
              <ComboboxItem key={item} value={item}>
                {item}
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
    </div>
  )
}

function QueryField({
  id,
  type,
  value,
  onChange,
}: {
  id: string
  type: string
  value: string
  onChange: (value: string) => void
}) {
  const reference = languageReference("traces", { type })
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id} className="text-13">
        {queryLabel(type)}
      </Label>
      <Textarea
        id={id}
        value={value}
        rows={2}
        maxLength={maxQueryLength}
        className="font-mono"
        onChange={(event) => onChange(event.target.value)}
      />
      {reference === null ? null : (
        <a
          href={reference.url}
          target="_blank"
          rel="noreferrer"
          className="self-start text-xs underline underline-offset-3"
        >
          {reference.label}
        </a>
      )}
    </div>
  )
}

export function TraceSearchForm({
  id,
  type,
  uid,
  value,
  onSubmit,
  answered = false,
  onEdited,
  serviceRef,
}: {
  id: string
  type: string
  uid: string
  value: TraceSearch
  onSubmit: (next: TraceFormSearch) => void
  answered?: boolean
  onEdited?: () => void
  serviceRef?: Ref<HTMLInputElement>
}) {
  const ids = useId()
  const editReported = useRef(false)
  const [service, setService] = useState(value.service ?? "")
  const [span, setSpan] = useState(value.span ?? "")
  const [min, setMin] = useState(value.min ?? "")
  const [max, setMax] = useState(value.max ?? "")
  const [errors, setErrors] = useState(value.errors === "1")
  const [q, setQ] = useState(value.q ?? "")
  const [checked, setChecked] = useState(false)
  const queryText = hasQueryText(type)
  const services = type !== "tempo"
  const queryReplacesFields = queryText && q.trim() !== ""
  const durations = durationProblems(min, max)
  const shownProblems =
    checked && !queryReplacesFields ? durations : noDurationProblems

  function edited<Value>(set: (next: Value) => void) {
    return (next: Value) => {
      set(next)
      if (!answered || editReported.current) return
      editReported.current = true
      onEdited?.()
    }
  }

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    setChecked(true)
    if (queryReplacesFields) {
      onSubmit({ q: optional(q) })
      return
    }
    if (durations.min !== null || durations.max !== null) {
      focusFirstInvalid(event.currentTarget)
      return
    }
    onSubmit({
      service: optional(service),
      span: optional(span),
      min: optional(min),
      max: optional(max),
      errors: errors ? "1" : undefined,
      q: queryText ? optional(q) : undefined,
    })
  }

  return (
    <form
      id={id}
      aria-label="Search traces"
      noValidate
      onSubmit={submit}
      className="flex flex-col gap-3"
    >
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {services ? (
          <ServiceCombobox
            ref={serviceRef}
            id={`${ids}-service`}
            value={service}
            onChange={edited(setService)}
            uid={uid}
            type={type}
            disabled={queryReplacesFields}
          />
        ) : (
          <TextField
            ref={serviceRef}
            id={`${ids}-service`}
            label={traceFilterLabels.service}
            value={service}
            onChange={edited(setService)}
            placeholder={anyServiceText}
            disabled={queryReplacesFields}
          />
        )}
        <TextField
          id={`${ids}-span`}
          label={traceFilterLabels.span}
          value={span}
          onChange={edited(setSpan)}
          placeholder={anySpanText}
          disabled={queryReplacesFields}
        />
        <TextField
          id={`${ids}-min`}
          label={traceFilterLabels.min}
          value={min}
          onChange={edited(setMin)}
          placeholder="250ms"
          problem={shownProblems.min}
          disabled={queryReplacesFields}
        />
        <TextField
          id={`${ids}-max`}
          label={traceFilterLabels.max}
          value={max}
          onChange={edited(setMax)}
          placeholder="2s"
          problem={shownProblems.max}
          disabled={queryReplacesFields}
        />
      </div>
      <Label className="gap-2 text-13 font-normal">
        <Checkbox
          checked={errors}
          disabled={queryReplacesFields}
          onCheckedChange={edited(setErrors)}
        />
        {traceFilterLabels.errors}
      </Label>
      {queryText ? (
        <QueryField
          id={`${ids}-q`}
          type={type}
          value={q}
          onChange={edited(setQ)}
        />
      ) : null}
    </form>
  )
}
