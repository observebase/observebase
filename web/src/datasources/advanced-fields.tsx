import { useState } from "react"

import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

import { fieldsOf, hasAdvancedProblem, type FormValues } from "./draft"

import { Field, TextField, type SectionProps } from "./form-fields"

export function AdvancedFields({
  baseId,
  values,
  problems,
  onChange,
}: SectionProps) {
  const [advanced, setAdvanced] = useState(false)
  if (!advanced && hasAdvancedProblem(problems)) setAdvanced(true)
  const fields = fieldsOf(values.type)
  return (
    <div className="flex flex-col gap-4">
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="w-fit px-0 font-semibold hover:bg-transparent"
        aria-expanded={advanced}
        aria-controls={`${baseId}-advanced`}
        onClick={() => setAdvanced((open) => !open)}
      >
        {advanced ? "Hide advanced settings" : "Show advanced settings"}
      </Button>
      <div
        id={`${baseId}-advanced`}
        hidden={!advanced}
        className="flex flex-col gap-4"
      >
        <TextField
          baseId={baseId}
          name="timeout"
          label="Query timeout"
          value={values.timeout}
          onValue={(timeout) => onChange({ timeout })}
          problems={problems}
          path="limits.timeout"
          placeholder="30s"
        />
        <TextField
          baseId={baseId}
          name="max-series"
          label="Max series"
          value={values.maxSeries}
          onValue={(maxSeries) => onChange({ maxSeries })}
          problems={problems}
          path="limits.max_series"
        />
        <TextField
          baseId={baseId}
          name="max-points"
          label="Max points"
          value={values.maxPoints}
          onValue={(maxPoints) => onChange({ maxPoints })}
          problems={problems}
          path="limits.max_points"
        />
        <TextField
          baseId={baseId}
          name="max-rows"
          label="Max rows"
          value={values.maxRows}
          onValue={(maxRows) => onChange({ maxRows })}
          problems={problems}
          path="limits.max_rows"
        />
        <TextField
          baseId={baseId}
          name="max-concurrent"
          label="Max concurrent queries"
          value={values.maxConcurrent}
          onValue={(maxConcurrent) => onChange({ maxConcurrent })}
          problems={problems}
          path="limits.max_concurrent_queries"
        />
        <TextField
          baseId={baseId}
          name="grafana"
          label="Grafana datasource ids"
          value={values.grafanaUids}
          onValue={(grafanaUids) => onChange({ grafanaUids })}
          problems={problems}
          path="grafana_uids"
        />
        {fields.index ? (
          <>
            <QueryLanguage
              values={values}
              onChange={onChange}
              baseId={baseId}
            />
            {(
              [
                [
                  "field-message",
                  "Message field",
                  "fieldMessage",
                  "fields.message",
                ],
                ["field-level", "Level field", "fieldLevel", "fields.level"],
                [
                  "field-service",
                  "Service field",
                  "fieldService",
                  "fields.service",
                ],
                [
                  "field-trace",
                  "Trace id field",
                  "fieldTraceId",
                  "fields.trace_id",
                ],
                [
                  "field-span",
                  "Span id field",
                  "fieldSpanId",
                  "fields.span_id",
                ],
              ] as const
            ).map(([name, label, key, path]) => (
              <TextField
                key={name}
                baseId={baseId}
                name={name}
                label={label}
                value={values[key]}
                onValue={(value) => onChange({ [key]: value })}
                problems={problems}
                path={path}
              />
            ))}
          </>
        ) : null}
      </div>
    </div>
  )
}

const languages = [
  { value: "", label: "Default" },
  { value: "kql", label: "KQL" },
  { value: "lucene", label: "Lucene" },
]

function QueryLanguage({
  values,
  onChange,
  baseId,
}: {
  values: FormValues
  onChange: (change: Partial<FormValues>) => void
  baseId: string
}) {
  const id = `${baseId}-language`
  return (
    <Field id={id} label="Query language">
      <Select
        items={languages}
        value={values.queryLanguage}
        onValueChange={(pick) => {
          if (pick === "" || pick === "kql" || pick === "lucene") {
            onChange({ queryLanguage: pick })
          }
        }}
      >
        <SelectTrigger id={id} className="w-full narrow:h-11">
          <SelectValue />
        </SelectTrigger>
        <SelectContent alignItemWithTrigger={false} align="start">
          {languages.map((language) => (
            <SelectItem key={language.value} value={language.value}>
              {language.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </Field>
  )
}
