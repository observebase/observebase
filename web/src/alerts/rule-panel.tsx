import {
  useId,
  useRef,
  useState,
  type RefObject,
  type SubmitEvent,
} from "react"
import { useQuery } from "@tanstack/react-query"

import { problemText } from "@/api/errors"
import { Field, Pick, type Item } from "@/components/pick"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Switch } from "@/components/ui/switch"
import { UnitInput } from "@/components/ui/unit-input"
import { PanelFields } from "@/dashboards/panel-fields"
import { datasourcesQuery } from "@/datasources/queries"
import { SidePanel } from "@/shell/side-panel"
import { signalText, signalUnit } from "@/studio/trigger-text"

import { useSaveAlertRule } from "./queries"
import {
  emptyRule,
  formOfRule,
  saveOfForm,
  watchedText,
  type AlertRule,
  type RuleForm,
} from "./rule-view"

const kindItems: readonly Item<RuleForm["kind"]>[] = [
  { value: "service_signal", label: "A service" },
  { value: "panel", label: "A dashboard panel" },
]

const signalItems: readonly Item<RuleForm["signal"]>[] = [
  { value: "error_rate", label: signalText.error_rate },
  { value: "p95_latency_ms", label: signalText.p95_latency_ms },
  { value: "request_rate", label: signalText.request_rate },
]

const comparisonItems: readonly Item<RuleForm["comparison"]>[] = [
  { value: "above", label: "above" },
  { value: "below", label: "below" },
]

type Props = {
  rule: AlertRule | null
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
}

export function RulePanel({ rule, onClose, trigger }: Props) {
  const ids = useId()
  const nameInput = useRef<HTMLInputElement>(null)
  const save = useSaveAlertRule()
  const [form, setForm] = useState(() =>
    rule === null ? emptyRule : formOfRule(rule)
  )
  const [invalid, setInvalid] = useState<string | null>(null)
  const problem = invalid ?? (save.isError ? problemText(save.error) : null)

  function change(patch: Partial<RuleForm>) {
    setForm((current) => ({ ...current, ...patch }))
    setInvalid(null)
    save.reset()
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (save.isPending) return
    const next = saveOfForm(form, rule)
    if (typeof next === "string") setInvalid(next)
    else save.mutate(next, { onSuccess: onClose })
  }

  return (
    <SidePanel
      title={rule === null ? "New alert rule" : `Edit ${rule.name}`}
      trigger={trigger}
      initialFocus={nameInput}
      closeDisabled={save.isPending}
      onClose={onClose}
      footer={
        <>
          <Button variant="outline" disabled={save.isPending} onClick={onClose}>
            Cancel
          </Button>
          <Button
            type="submit"
            form={`${ids}-form`}
            focusableWhenDisabled
            disabled={save.isPending}
            aria-busy={save.isPending}
          >
            {rule === null ? "Create rule" : "Save changes"}
          </Button>
        </>
      }
    >
      <form
        id={`${ids}-form`}
        noValidate
        onSubmit={submit}
        className="flex flex-col gap-4"
      >
        <Field label="Name">
          <Input
            ref={nameInput}
            aria-label="Name"
            autoComplete="off"
            className="narrow:h-11"
            placeholder="Checkout errors"
            value={form.name}
            onChange={(event) => change({ name: event.target.value })}
          />
        </Field>
        {rule === null ? (
          <SourceFields form={form} change={change} disabled={save.isPending} />
        ) : (
          <Field label="Watch">
            <p className="text-13">{watchedText(rule)}</p>
          </Field>
        )}
        <Field label="When it is">
          <div className="flex flex-wrap items-center gap-2">
            <Pick
              label="Comparison"
              value={form.comparison}
              items={comparisonItems}
              className="min-w-28 narrow:h-11"
              onChange={(comparison) => change({ comparison })}
            />
            <UnitInput
              aria-label="Threshold"
              inputMode="decimal"
              autoComplete="off"
              groupClassName="w-40 bg-background narrow:h-11"
              suffix={
                form.kind === "panel"
                  ? undefined
                  : signalUnit[form.signal].trim()
              }
              value={form.threshold}
              onChange={(event) => change({ threshold: event.target.value })}
            />
          </div>
        </Field>
        <Field label="For at least">
          <UnitInput
            aria-label="For at least"
            inputMode="decimal"
            autoComplete="off"
            groupClassName="w-40 bg-background narrow:h-11"
            suffix="minutes"
            value={form.holdMinutes}
            onChange={(event) => change({ holdMinutes: event.target.value })}
          />
        </Field>
        <Field label="Severity (optional)">
          <Input
            aria-label="Severity"
            autoComplete="off"
            className="w-40 narrow:h-11"
            placeholder="critical"
            value={form.severity}
            onChange={(event) => change({ severity: event.target.value })}
          />
        </Field>
        {rule === null ? null : (
          <Label className="gap-2 font-normal narrow:min-h-11">
            <Switch
              checked={form.active}
              onCheckedChange={(active) => change({ active })}
            />
            Check this rule
          </Label>
        )}
        {problem === null ? null : (
          <Alert variant="destructive">
            <AlertDescription>{problem}</AlertDescription>
          </Alert>
        )}
      </form>
    </SidePanel>
  )
}

function SourceFields({
  form,
  change,
  disabled,
}: {
  form: RuleForm
  change: (patch: Partial<RuleForm>) => void
  disabled: boolean
}) {
  return (
    <>
      <Field label="Watch">
        <Pick
          label="Kind"
          value={form.kind}
          items={kindItems}
          className="min-w-52 narrow:h-11"
          onChange={(kind) => change({ kind, dashboardId: "", panelId: "" })}
        />
      </Field>
      {form.kind === "panel" ? (
        <>
          <PanelFields
            disabled={disabled}
            onChange={(chosen) =>
              change({
                dashboardId: chosen?.dashboardId ?? "",
                panelId: chosen?.panel.id ?? "",
              })
            }
          />
          <p className="text-xs text-muted-foreground">
            The rule reads the last 15 minutes of the saved panel, with the
            saved values of its variables. Everyone must be able to read the
            dashboard and its datasources.
          </p>
        </>
      ) : (
        <SignalFields form={form} change={change} />
      )}
    </>
  )
}

function SignalFields({
  form,
  change,
}: {
  form: RuleForm
  change: (patch: Partial<RuleForm>) => void
}) {
  const datasources = useQuery(datasourcesQuery()).data
  return (
    <>
      <Field label="Read from">
        <Pick
          label="Datasource"
          value={form.datasourceUid}
          items={(datasources ?? [])
            .filter((datasource) => datasource.type === "prometheus")
            .map(({ uid, name }) => ({ value: uid, label: name }))}
          className="min-w-52 narrow:h-11"
          onChange={(datasourceUid) => change({ datasourceUid })}
        />
      </Field>
      <Field label="Signal">
        <Pick
          label="Signal"
          value={form.signal}
          items={signalItems}
          className="min-w-52 narrow:h-11"
          onChange={(signal) => change({ signal })}
        />
      </Field>
      <Field label="Service">
        <Input
          aria-label="Service"
          autoComplete="off"
          className="narrow:h-11"
          placeholder="Every service"
          value={form.service}
          onChange={(event) => change({ service: event.target.value })}
        />
      </Field>
    </>
  )
}
