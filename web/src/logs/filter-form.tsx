import { useState, type SubmitEvent } from "react"
import { useQuery } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { labelValuesQuery } from "@/panel-editor/queries"

import {
  OperatorField,
  SuggestBox,
  ValueField,
  withValue,
} from "./filter-fields"
import {
  pillOptions,
  type NewPill,
  type Pill,
  type RangeOperator,
} from "./pills"
import { useLogsWorkspace } from "./workspace"

type FormOperator = "is" | "is not" | "is one of" | "exists" | "between"

const operatorLabels: { value: FormOperator; label: string }[] = [
  { value: "is", label: "is" },
  { value: "is not", label: "is not" },
  { value: "is one of", label: "is one of" },
  { value: "exists", label: "exists" },
  { value: "between", label: "between" },
]

function offeredOperators(type: string) {
  const { kinds } = pillOptions(type)
  return operatorLabels.filter(({ value }) => {
    switch (value) {
      case "is":
      case "is not":
        return kinds.includes("is")
      case "is one of":
        return kinds.includes("oneOf")
      case "exists":
        return kinds.includes("exists")
      case "between":
        return kinds.includes("range")
    }
  })
}

function operatorOf(initial: Pill | undefined): FormOperator {
  if (initial === undefined) return "is"
  switch (initial.kind) {
    case "is":
      return initial.negate ? "is not" : "is"
    case "oneOf":
      return "is one of"
    case "exists":
      return "exists"
    case "range":
      return "between"
  }
}

const boundLabels: Record<RangeOperator, string> = {
  ">": "Greater than",
  ">=": "At least",
  "<": "Less than",
  "<=": "At most",
}

function boundOf(
  initial: Pill | undefined,
  exclusive: RangeOperator,
  inclusive: RangeOperator
): Bound {
  return initial?.op === exclusive || initial?.op === inclusive
    ? { op: initial.op, value: initial.value ?? "" }
    : { op: inclusive, value: "" }
}

function countText(count: number, truncated: boolean): string {
  const noun = count === 1 ? "value" : "values"
  return `${count.toLocaleString("en")}${truncated ? "+" : ""} ${noun} in the range`
}

const suggestionsClass = "min-w-(--anchor-width)"

type Bound = { op: RangeOperator; value: string }

type Answers = {
  name: string
  operator: FormOperator
  value: string
  values: string[]
  bounds: Bound[]
}

function isComplete({ name, operator, value, values, bounds }: Answers) {
  if (name === "") return false
  switch (operator) {
    case "exists":
      return true
    case "between":
      return bounds.some((bound) => bound.value !== "")
    case "is one of":
      return values.length > 0 || value !== ""
    case "is":
    case "is not":
      return value !== ""
  }
}

function pillsOf(
  initial: Pill | undefined,
  { name, operator, value, values, bounds }: Answers
): NewPill[] {
  const kept = {
    field: name,
    pinned: initial?.pinned ?? false,
    paused: initial?.paused ?? false,
    ...(initial?.line === true && initial.field === name
      ? { line: true as const }
      : {}),
  }
  switch (operator) {
    case "is":
    case "is not":
      return [
        {
          ...kept,
          kind: "is",
          value,
          negate: operator === "is not",
        },
      ]
    case "is one of":
      return [{ ...kept, kind: "oneOf", values, negate: false }]
    case "exists":
      return [
        {
          ...kept,
          kind: "exists",
          negate: initial?.kind === "exists" && initial.negate,
        },
      ]
    case "between":
      return bounds
        .filter((bound) => bound.value !== "")
        .map((bound) => ({
          ...kept,
          kind: "range",
          op: bound.op,
          value: bound.value,
          negate: false,
        }))
  }
}

function BoundField({
  label,
  value,
  onChange,
  placeholder,
}: {
  label: string
  value: string
  onChange: (next: string) => void
  placeholder: string
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label>{label}</Label>
      <Input
        aria-label={label}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
      />
    </div>
  )
}

export function FilterForm({
  initial,
  fields,
  onSubmit,
  onCancel,
}: {
  initial?: Pill
  fields: readonly string[]
  onSubmit: (pills: NewPill[]) => void
  onCancel: () => void
}) {
  const { datasource, range } = useLogsWorkspace()
  const operators = offeredOperators(datasource.type)
  const [field, setField] = useState(initial?.field ?? "")
  const [operator, setOperator] = useState<FormOperator>(() =>
    operatorOf(initial)
  )
  const [value, setValue] = useState(
    initial?.kind === "is" ? (initial.value ?? "") : ""
  )
  const [values, setValues] = useState(
    initial?.kind === "oneOf" ? (initial.values ?? []) : []
  )
  const { op: lowerOp, value: initialLower } = boundOf(initial, ">", ">=")
  const { op: upperOp, value: initialUpper } = boundOf(initial, "<", "<=")
  const [lower, setLower] = useState(initialLower)
  const [upper, setUpper] = useState(initialUpper)
  const name = field.trim()
  const oneOf = operator === "is one of"
  const suggestsValues =
    operator === "is" || operator === "is not" || operator === "is one of"
  const known = fields.includes(name)
  const suggestions = useQuery({
    ...labelValuesQuery(datasource.uid, name, {
      from: range.from,
      to: range.to,
    }),
    enabled: suggestsValues && known,
  })
  const pending = value.trim()
  const bounds: Bound[] = [
    { op: lowerOp, value: lower.trim() },
    { op: upperOp, value: upper.trim() },
  ]
  const complete = isComplete({
    name,
    operator,
    value: pending,
    values,
    bounds,
  })

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    if (oneOf && pending !== "") {
      setValues(withValue(values, pending))
      setValue("")
      return
    }
    if (!complete) return
    onSubmit(
      pillsOf(initial, { name, operator, value: pending, values, bounds })
    )
  }

  return (
    <form onSubmit={submit} className="flex flex-col gap-2.5">
      <div className="flex flex-col gap-1.5">
        <Label>Field</Label>
        <SuggestBox
          label="Field"
          value={field}
          onChange={setField}
          items={fields}
          placeholder="service.name"
          autoFocus
          contentClassName={suggestionsClass}
        />
      </div>
      <OperatorField
        operators={operators}
        value={operator}
        onChange={setOperator}
      />
      {operator === "exists" ? null : operator === "between" ? (
        <div className="grid grid-cols-2 gap-2">
          <BoundField
            label={boundLabels[lowerOp]}
            value={lower}
            onChange={setLower}
            placeholder="400"
          />
          <BoundField
            label={boundLabels[upperOp]}
            value={upper}
            onChange={setUpper}
            placeholder="599"
          />
        </div>
      ) : (
        <ValueField
          oneOf={oneOf}
          values={values}
          onValuesChange={setValues}
          value={value}
          onChange={setValue}
          suggestions={suggestions.data?.values ?? []}
          placeholder="checkout"
          contentClassName={suggestionsClass}
        >
          {suggestions.data !== undefined ? (
            <p className="text-xs text-muted-foreground">
              {countText(
                suggestions.data.values.length,
                suggestions.data.truncated
              )}
            </p>
          ) : null}
        </ValueField>
      )}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
          Cancel
        </Button>
        <Button type="submit" size="sm" disabled={!complete}>
          {initial === undefined ? "Add filter" : "Save"}
        </Button>
      </div>
    </form>
  )
}
