import { PlusIcon, XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { cn } from "@/lib/utils"

import { fieldsOf, toggleClear, type SavedCredentials } from "./draft"

import { describedBy, Field, TextField, type SectionProps } from "./form-fields"

function CredentialField({
  baseId,
  name,
  label,
  isSet,
  value,
  cleared,
  error,
  onValue,
  onToggleClear,
}: {
  baseId: string
  name: string
  label: string
  isSet: boolean
  value: string
  cleared: boolean
  error?: string | undefined
  onValue: (value: string) => void
  onToggleClear: () => void
}) {
  const id = `${baseId}-${name}`
  const hint = cleared ? "Will be removed" : isSet ? "Set" : "Not set"
  return (
    <Field id={id} label={label} hint={hint} error={error}>
      <div className="flex gap-1.5">
        <Input
          id={id}
          type="password"
          autoComplete="new-password"
          spellCheck={false}
          disabled={cleared}
          placeholder={isSet ? "Unchanged" : ""}
          className="font-mono narrow:h-11"
          value={value}
          aria-invalid={error !== undefined}
          aria-describedby={describedBy(id, error, hint)}
          onChange={(event) => onValue(event.target.value)}
        />
        {isSet ? (
          <Button
            type="button"
            variant="outline"
            className="narrow:h-11"
            aria-pressed={cleared}
            aria-label={`${cleared ? "Keep" : "Clear"} ${label.toLowerCase()}`}
            onClick={onToggleClear}
          >
            {cleared ? "Keep" : "Clear"}
          </Button>
        ) : null}
      </div>
    </Field>
  )
}

export function CredentialFields({
  baseId,
  values,
  problems,
  saved,
  onChange,
}: SectionProps & { saved: SavedCredentials }) {
  const fields = fieldsOf(values.type)
  return (
    <fieldset className="flex flex-col gap-4">
      <legend className="mb-2 text-13 font-semibold">Credentials</legend>
      <p className="-mt-1 text-xs text-muted-foreground">
        Stored encrypted and never shown again.
      </p>
      <TextField
        baseId={baseId}
        name="username"
        label="Username"
        value={values.username}
        onValue={(username) => onChange({ username })}
        problems={problems}
        path="username"
      />
      <CredentialField
        baseId={baseId}
        name="password"
        label="Password"
        isSet={saved.password}
        value={values.password}
        cleared={values.clear.includes("password")}
        error={problems["secrets.password"]}
        onValue={(password) => onChange({ password })}
        onToggleClear={() =>
          onChange({
            clear: toggleClear(values.clear, "password"),
            password: "",
          })
        }
      />
      {fields.bearerToken ? (
        <CredentialField
          baseId={baseId}
          name="bearer"
          label="Bearer token"
          isSet={saved.bearerToken}
          value={values.bearerToken}
          cleared={values.clear.includes("bearer_token")}
          error={problems["secrets.bearer_token"]}
          onValue={(bearerToken) => onChange({ bearerToken })}
          onToggleClear={() =>
            onChange({
              clear: toggleClear(values.clear, "bearer_token"),
              bearerToken: "",
            })
          }
        />
      ) : null}
      {fields.apiKey ? (
        <CredentialField
          baseId={baseId}
          name="api-key"
          label="API key"
          isSet={saved.apiKey}
          value={values.apiKey}
          cleared={values.clear.includes("api_key")}
          error={problems["secrets.api_key"]}
          onValue={(apiKey) => onChange({ apiKey })}
          onToggleClear={() =>
            onChange({
              clear: toggleClear(values.clear, "api_key"),
              apiKey: "",
            })
          }
        />
      ) : null}
      {fields.headers ? (
        <HeaderFields
          values={values}
          problems={problems}
          saved={saved}
          onChange={onChange}
        />
      ) : null}
    </fieldset>
  )
}

function HeaderFields({
  values,
  problems,
  saved,
  onChange,
}: Omit<SectionProps, "baseId"> & { saved: SavedCredentials }) {
  function setHeader(
    index: number,
    change: Partial<{ name: string; value: string }>
  ) {
    onChange({
      headers: values.headers.map((row, at) =>
        at === index ? { ...row, ...change } : row
      ),
    })
  }

  return (
    <div className="flex flex-col gap-2">
      <span className="text-13 font-medium">Request headers</span>
      <p className="text-xs text-muted-foreground">
        Values are credentials: stored encrypted and never shown again.
      </p>
      {problems["secrets.headers"] === undefined ? null : (
        <p className="text-xs text-destructive">
          {problems["secrets.headers"]}
        </p>
      )}
      {saved.headers.map((name) => {
        const cleared = values.clear.includes(`header:${name}`)
        return (
          <div key={name} className="flex items-center gap-1.5">
            <span
              className={cn(
                "min-w-0 flex-1 truncate font-mono text-xs",
                cleared && "line-through"
              )}
            >
              {name}
            </span>
            <span className="text-xs text-muted-foreground">
              {cleared ? "Removed on save" : "Set"}
            </span>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="narrow:h-11"
              aria-pressed={cleared}
              aria-label={`${cleared ? "Keep" : "Clear"} header ${name}`}
              onClick={() =>
                onChange({
                  clear: toggleClear(values.clear, `header:${name}`),
                })
              }
            >
              {cleared ? "Keep" : "Clear"}
            </Button>
          </div>
        )
      })}
      {values.headers.map((row, index) => {
        const error = problems[`headers.${index}`]
        return (
          <div key={index} className="flex flex-col gap-1">
            <div className="flex gap-1.5">
              <Input
                aria-label={`Header ${index + 1} name`}
                autoComplete="off"
                spellCheck={false}
                placeholder="X-Org-Id"
                className="font-mono narrow:h-11"
                value={row.name}
                aria-invalid={error !== undefined}
                onChange={(event) =>
                  setHeader(index, { name: event.target.value })
                }
              />
              <Input
                aria-label={`Header ${index + 1} value`}
                type="password"
                autoComplete="new-password"
                spellCheck={false}
                placeholder="Value"
                className="font-mono narrow:h-11"
                value={row.value}
                aria-invalid={error !== undefined}
                onChange={(event) =>
                  setHeader(index, { value: event.target.value })
                }
              />
              <Button
                type="button"
                size="icon"
                className="narrow:size-11"
                aria-label={`Remove header ${index + 1}`}
                onClick={() =>
                  onChange({
                    headers: values.headers.filter((_, at) => at !== index),
                  })
                }
              >
                <XIcon aria-hidden="true" />
              </Button>
            </div>
            {error === undefined ? null : (
              <p className="text-xs text-destructive">{error}</p>
            )}
          </div>
        )
      })}
      <div>
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="narrow:h-11"
          onClick={() =>
            onChange({
              headers: [...values.headers, { name: "", value: "" }],
            })
          }
        >
          <PlusIcon aria-hidden="true" />
          Add header
        </Button>
      </div>
    </div>
  )
}
