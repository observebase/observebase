import { useId } from "react"

import { Field } from "@/components/pick"
import { Button } from "@/components/ui/button"
import { FieldError } from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { ZoneControl } from "@/scope/scope-bar"

import { scheduleOf, type TriggerFormState } from "./trigger-form-state"
import { scheduleSentence } from "./trigger-text"

const presets = [
  { label: "Every hour", cron: "0 * * * *" },
  { label: "Every day at 09:00", cron: "0 9 * * *" },
  { label: "Weekdays at 09:00", cron: "0 9 * * 1-5" },
  { label: "Every Monday at 09:00", cron: "0 9 * * 1" },
]

export function ScheduleFields({
  form,
  change,
}: {
  form: TriggerFormState
  change: (patch: Partial<TriggerFormState>) => void
}) {
  const noteId = useId()
  const schedule = scheduleOf(form)
  return (
    <>
      <Field label="When it runs, as a cron expression">
        <Input
          autoComplete="off"
          spellCheck={false}
          className="w-52 bg-background font-mono"
          placeholder={form.savedInterval === null ? "0 9 * * *" : undefined}
          value={form.cron}
          onChange={(event) => change({ cron: event.target.value })}
          aria-label="Cron expression"
          aria-invalid={typeof schedule === "string"}
          aria-describedby={noteId}
        />
        {typeof schedule === "string" ? (
          <FieldError id={noteId}>{schedule}</FieldError>
        ) : (
          <p id={noteId} className="text-xs text-muted-foreground">
            {scheduleSentence(schedule)}
          </p>
        )}
        <div
          role="group"
          aria-label="Common schedules"
          className="flex flex-wrap gap-1.5 pt-1"
        >
          {presets.map(({ label, cron }) => (
            <Button
              key={cron}
              size="sm"
              variant="outline"
              onClick={() => change({ cron })}
            >
              {label}
            </Button>
          ))}
        </div>
      </Field>
      <Field label="Time zone">
        <ZoneControl
          value={form.timeZone}
          className="w-56 bg-background"
          onChange={(timeZone) => change({ timeZone })}
        />
      </Field>
    </>
  )
}
