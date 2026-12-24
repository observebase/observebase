import { useId, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"

import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { UnitInput } from "@/components/ui/unit-input"
import { datasourcesQuery } from "@/datasources/queries"
import { foldersQuery } from "@/folders/queries"
import { sameJson } from "@/lib/json"
import { cn } from "@/lib/utils"
import {
  eventTypeLabels,
  toggleEventType,
} from "@/settings/webhooks/event-types"

import { activitySections } from "./activity-sections"
import { EditorFrame } from "./draft-editors"
import {
  createTriggerBody,
  triggerFormOfDraft,
  type ScopeKind,
  type TriggerFormState,
} from "./trigger-form-state"
import { signalText, signalUnit } from "./trigger-text"
import type { CreateTrigger } from "./triggers"

type Item<T extends string> = { value: T; label: string }

const scopeItems: readonly Item<ScopeKind>[] = [
  { value: "any", label: "Anything the owner can see" },
  { value: "dashboard", label: "One dashboard" },
  { value: "folder", label: "One folder" },
  { value: "observation", label: "One observation" },
]

const signalItems: readonly Item<TriggerFormState["signal"]>[] = [
  { value: "error_rate", label: signalText.error_rate },
  { value: "p95_latency_ms", label: signalText.p95_latency_ms },
  { value: "request_rate", label: signalText.request_rate },
]

const comparisonItems: readonly Item<TriggerFormState["comparison"]>[] = [
  { value: "above", label: "above" },
  { value: "below", label: "below" },
]

function Pick<T extends string>({
  label,
  value,
  items,
  onChange,
  className = "min-w-40",
}: {
  label: string
  value: T
  items: readonly Item<T>[]
  onChange: (next: T) => void
  className?: string
}) {
  return (
    <Select
      items={items}
      value={value}
      onValueChange={(next: string | null) => {
        const chosen = items.find((item) => item.value === next)
        if (chosen !== undefined) onChange(chosen.value)
      }}
    >
      <SelectTrigger
        aria-label={label}
        className={cn(className, "bg-background")}
      >
        <SelectValue placeholder={label} />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1">
      <span className="text-xs text-muted-foreground">{label}</span>
      {children}
    </div>
  )
}

type Change = (patch: Partial<TriggerFormState>) => void

function EventFields({
  form,
  change,
}: {
  form: TriggerFormState
  change: Change
}) {
  const folders = useQuery(foldersQuery()).data
  const [pinned] = useState(form.eventTypes)
  const [filter, setFilter] = useState("")
  const baseId = useId()
  const sections = activitySections(pinned, filter)
  return (
    <>
      <Field label="Activity that wakes it">
        <Input
          type="search"
          aria-label="Filter activity"
          autoComplete="off"
          className="bg-background"
          placeholder="Filter activity"
          value={filter}
          onChange={(event) => setFilter(event.target.value)}
        />
        <div
          role="group"
          aria-label="Event types"
          className="flex max-h-72 flex-col gap-2 overflow-auto rounded-card border bg-background p-2"
        >
          {sections.length === 0 ? (
            <p className="py-0.5 text-13 text-muted-foreground">
              No activity matches.
            </p>
          ) : null}
          {sections.map((section) => (
            <div key={section.key} className="flex flex-col gap-1">
              <span
                id={`${baseId}-${section.key}`}
                className="text-xs font-medium text-muted-foreground"
              >
                {section.label}
              </span>
              <ul
                aria-labelledby={`${baseId}-${section.key}`}
                className="flex flex-col gap-1"
              >
                {section.types.map((type) => (
                  <li key={type}>
                    <Label className="gap-2 py-0.5 font-normal">
                      <Checkbox
                        checked={form.eventTypes.includes(type)}
                        onCheckedChange={(on) =>
                          change({
                            eventTypes: toggleEventType(
                              form.eventTypes,
                              type,
                              on
                            ),
                          })
                        }
                      />
                      {eventTypeLabels[type]}
                    </Label>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
      </Field>
      <Field label="Where">
        <div className="flex flex-wrap gap-2">
          <Pick
            label="Scope"
            value={form.scopeKind}
            items={scopeItems}
            className="min-w-52"
            onChange={(scopeKind) => change({ scopeKind, scopeId: "" })}
          />
          {form.scopeKind === "folder" ? (
            <Pick
              label="Folder"
              value={form.scopeId}
              items={(folders ?? []).map((folder) => ({
                value: folder.id,
                label: folder.title,
              }))}
              onChange={(id) => change({ scopeId: id })}
            />
          ) : null}
          {form.scopeKind === "dashboard" ||
          form.scopeKind === "observation" ? (
            <Input
              aria-label={`Id of the ${form.scopeKind}`}
              autoComplete="off"
              className="w-72 bg-background"
              placeholder="Id from its address"
              value={form.scopeId}
              onChange={(event) => change({ scopeId: event.target.value })}
            />
          ) : null}
        </div>
      </Field>
    </>
  )
}

function RuleFields({
  form,
  change,
  datasourceUids,
}: {
  form: TriggerFormState
  change: Change
  datasourceUids: readonly string[]
}) {
  const datasources = useQuery(datasourcesQuery()).data
  const readable = (datasources ?? []).filter(
    (datasource) =>
      datasource.type === "prometheus" &&
      (datasourceUids.length === 0 || datasourceUids.includes(datasource.uid))
  )
  return (
    <>
      <Field label="Watch">
        <div className="flex flex-wrap items-center gap-2">
          <Pick
            label="Signal"
            value={form.signal}
            items={signalItems}
            onChange={(signal) => change({ signal })}
          />
          <Input
            aria-label="Service"
            autoComplete="off"
            className="w-40 bg-background"
            placeholder="checkout"
            value={form.service}
            onChange={(event) => change({ service: event.target.value })}
          />
        </div>
      </Field>
      <Field label="When it is">
        <div className="flex flex-wrap items-center gap-2">
          <Pick
            label="Comparison"
            value={form.comparison}
            items={comparisonItems}
            className="min-w-28"
            onChange={(comparison) => change({ comparison })}
          />
          <UnitInput
            aria-label="Threshold"
            inputMode="decimal"
            autoComplete="off"
            groupClassName="w-40 bg-background"
            suffix={signalUnit[form.signal].trim()}
            value={form.threshold}
            onChange={(event) => change({ threshold: event.target.value })}
          />
          <UnitInput
            aria-label="For"
            inputMode="decimal"
            autoComplete="off"
            groupClassName="w-40 bg-background"
            suffix="minutes"
            value={form.holdMinutes}
            onChange={(event) => change({ holdMinutes: event.target.value })}
          />
        </div>
      </Field>
      <Field label="Read from">
        <Pick
          label="Datasource"
          value={form.datasourceUid}
          items={readable.map((datasource) => ({
            value: datasource.uid,
            label: datasource.name,
          }))}
          className="min-w-52"
          onChange={(uid) => change({ datasourceUid: uid })}
        />
      </Field>
    </>
  )
}

export function TriggerEditor({
  trigger,
  datasourceUids,
  busy,
  problem,
  onDone,
  onCancel,
}: {
  trigger: CreateTrigger
  datasourceUids: readonly string[]
  busy: boolean
  problem: string | null
  onDone: (next: CreateTrigger | null) => void
  onCancel: () => void
}) {
  const [form, setForm] = useState(() => triggerFormOfDraft(trigger))
  const [invalid, setInvalid] = useState<string | null>(null)
  const change: Change = (patch) => {
    setForm((current) => ({ ...current, ...patch }))
    setInvalid(null)
  }
  return (
    <EditorFrame
      problem={invalid ?? problem}
      busy={busy}
      onCancel={onCancel}
      onDone={() => {
        const built = createTriggerBody(form)
        if ("problem" in built) {
          setInvalid(built.problem)
          return
        }
        const next: CreateTrigger = {
          ...built.body,
          ...(trigger.state === undefined ? {} : { state: trigger.state }),
        }
        onDone(sameJson(next, trigger) ? null : next)
      }}
    >
      {form.kind === "event" ? (
        <EventFields form={form} change={change} />
      ) : null}
      {form.kind === "rule" ? (
        <RuleFields
          form={form}
          change={change}
          datasourceUids={datasourceUids}
        />
      ) : null}
      {form.kind === "schedule" ? (
        <Field label="Every">
          <UnitInput
            aria-label="Every"
            inputMode="decimal"
            autoComplete="off"
            groupClassName="w-40 bg-background"
            suffix="minutes"
            value={form.everyMinutes}
            onChange={(event) => change({ everyMinutes: event.target.value })}
          />
        </Field>
      ) : null}
      <Field label="Quiet time after a wake">
        <UnitInput
          aria-label="Quiet time"
          inputMode="decimal"
          autoComplete="off"
          groupClassName="w-40 bg-background"
          suffix="minutes"
          value={form.cooldownMinutes}
          onChange={(event) => change({ cooldownMinutes: event.target.value })}
        />
      </Field>
    </EditorFrame>
  )
}
