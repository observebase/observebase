import { useId, type ReactNode, type RefObject } from "react"

import { Checkbox } from "@/components/ui/checkbox"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"

import {
  addressHint,
  audienceChoices,
  datasourceTypes,
  type DatasourceType,
  fieldsOf,
  isAudience,
  type FormValues,
  type Problems,
  type SavedCredentials,
} from "./draft"
import { AdvancedFields } from "./advanced-fields"
import { CredentialFields } from "./credential-fields"
import { SourceKindSelect } from "./source-kind-select"

import { describedBy, Field, TextField, type SectionProps } from "./form-fields"

type Props = {
  mode: "create" | "edit"
  values: FormValues
  problems: Problems
  saved: SavedCredentials
  onChange: (change: Partial<FormValues>) => void
  onPickMcp: () => void
  firstInputRef: RefObject<HTMLElement | null>
  types?: readonly DatasourceType[]
  userGroups?: ReactNode
}

export function DatasourceForm({
  mode,
  values,
  problems,
  saved,
  onChange,
  onPickMcp,
  firstInputRef,
  types,
  userGroups,
}: Props) {
  const baseId = useId()
  const typeId = `${baseId}-type`

  return (
    <div className="flex flex-col gap-4">
      {mode === "create" ? (
        <Field id={typeId} label="Type" error={problems.type}>
          <SourceKindSelect
            id={typeId}
            value={values.type}
            triggerRef={firstInputRef}
            {...(types === undefined ? {} : { types })}
            invalid={problems.type !== undefined}
            describedBy={describedBy(typeId, problems.type)}
            onChange={(kind) => {
              if (kind === "mcp") onPickMcp()
              else onChange({ type: kind })
            }}
          />
        </Field>
      ) : (
        <div className="flex flex-col gap-0.5 text-13">
          <span className="font-medium">
            {datasourceTypes.find((type) => type.value === values.type)?.label}
          </span>
          <span className="font-mono text-xs text-muted-foreground">
            {values.uid}
          </span>
        </div>
      )}
      {mode === "create" ? (
        <TextField
          baseId={baseId}
          name="uid"
          label="Id"
          value={values.uid}
          onValue={(uid) => onChange({ uid })}
          problems={problems}
          path="uid"
          placeholder="prometheus-prod"
        />
      ) : null}
      <TextField
        baseId={baseId}
        name="name"
        label="Name"
        value={values.name}
        onValue={(name) => onChange({ name })}
        problems={problems}
        path="name"
        placeholder="Production Prometheus"
        mono={false}
        inputRef={mode === "edit" ? firstInputRef : undefined}
      />
      <TextField
        baseId={baseId}
        name="address"
        label="Address"
        value={values.address}
        onValue={(address) => onChange({ address })}
        problems={problems}
        path="address"
        placeholder={addressHint(values.type)}
      />
      <ConnectionFields
        baseId={baseId}
        values={values}
        problems={problems}
        onChange={onChange}
      />

      <fieldset className="flex flex-col gap-2">
        <legend className="mb-1 text-13 font-semibold">Who can use it</legend>
        <RadioGroup
          value={values.audience}
          onValueChange={(pick) => {
            if (isAudience(pick)) onChange({ audience: pick })
          }}
        >
          {audienceChoices.map((choice) => (
            <label
              key={choice.value}
              className="flex min-h-7 items-center gap-2 text-13 narrow:min-h-11"
            >
              <RadioGroupItem value={choice.value} />
              {choice.label}
            </label>
          ))}
        </RadioGroup>
        {userGroups}
      </fieldset>

      <CredentialFields
        baseId={baseId}
        values={values}
        problems={problems}
        saved={saved}
        onChange={onChange}
      />
      <AdvancedFields
        baseId={baseId}
        values={values}
        problems={problems}
        onChange={onChange}
      />
    </div>
  )
}

function ConnectionFields({
  baseId,
  values,
  problems,
  onChange,
}: SectionProps) {
  const fields = fieldsOf(values.type)
  return (
    <>
      {fields.database ? (
        <>
          <TextField
            baseId={baseId}
            name="database"
            label="Database"
            value={values.database}
            onValue={(database) => onChange({ database })}
            problems={problems}
            path="database"
            placeholder="otel"
          />
          <label className="flex min-h-7 items-center gap-2 text-13 narrow:min-h-11">
            <Checkbox
              checked={values.tls}
              onCheckedChange={(tls) => onChange({ tls })}
            />
            Connect over TLS
          </label>
        </>
      ) : null}
      {fields.tenantId ? (
        <TextField
          baseId={baseId}
          name="tenant"
          label="Tenant"
          value={values.tenantId}
          onValue={(tenantId) => onChange({ tenantId })}
          problems={problems}
          path="tenant_id"
        />
      ) : null}
      {fields.scrapeInterval ? (
        <TextField
          baseId={baseId}
          name="scrape"
          label="Scrape interval"
          value={values.scrapeInterval}
          onValue={(scrapeInterval) => onChange({ scrapeInterval })}
          problems={problems}
          path="scrape_interval"
          placeholder="15s"
        />
      ) : null}
      {fields.index ? (
        <>
          <TextField
            baseId={baseId}
            name="index"
            label="Index pattern"
            value={values.index}
            onValue={(index) => onChange({ index })}
            problems={problems}
            path="index"
            placeholder="logs-*"
          />
          <TextField
            baseId={baseId}
            name="time-field"
            label="Time field"
            value={values.timeField}
            onValue={(timeField) => onChange({ timeField })}
            problems={problems}
            path="time_field"
            placeholder="@timestamp"
          />
        </>
      ) : null}
    </>
  )
}
