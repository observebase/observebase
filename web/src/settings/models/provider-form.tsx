import {
  useId,
  useState,
  type ReactNode,
  type RefObject,
  type SubmitEvent,
} from "react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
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
import { Textarea } from "@/components/ui/textarea"
import { effortName } from "@/settings/format"
import { docsPageUrl } from "@/lib/docs"
import { cn } from "@/lib/utils"

import {
  defaultEffortLabel,
  effortsOf,
  emptyInput,
  inputOf,
  isProviderKind,
  kindLabel,
  providerKinds,
  providerProblems,
  type ProviderInput,
  type ProviderProblems,
} from "./provider-problems"
import type { ModelProvider } from "./queries"

type Props = {
  formId: string
  secretKeySet: boolean
  serverError: string | null
  onSubmit: (input: ProviderInput) => void
  firstInputRef: RefObject<HTMLInputElement | null>
  stored?: ModelProvider
}

const providerDefault = "default"

function Field({
  id,
  label,
  error,
  children,
}: {
  id: string
  label: string
  error?: string | undefined
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id} className="text-13 font-medium">
        {label}
      </Label>
      {children}
      {error === undefined ? null : (
        <p id={`${id}-error`} className="text-xs text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

function NoSecretKeyNote() {
  return (
    <Alert role="note">
      <AlertTitle>No secret key is set</AlertTitle>
      <AlertDescription>
        This server cannot store an API key until{" "}
        <code className="font-mono wrap-anywhere">OBSERVEBASE_SECRET_KEY</code>{" "}
        is set and the server is restarted. A provider that needs no API key
        works without it.{" "}
        <a
          href={docsPageUrl("reference/configuration#stored-secrets")}
          target="_blank"
          rel="noreferrer"
        >
          Read how to set it
          <span className="sr-only"> (opens in a new tab)</span>
        </a>
      </AlertDescription>
    </Alert>
  )
}

export function ProviderForm({
  formId,
  secretKeySet,
  serverError,
  onSubmit,
  firstInputRef,
  stored,
}: Props) {
  const baseId = useId()
  const [values, setValues] = useState<ProviderInput>(
    stored === undefined ? emptyInput : inputOf(stored)
  )
  const [problems, setProblems] = useState<ProviderProblems>({})
  const change = (patch: Partial<ProviderInput>) =>
    setValues((current) => ({ ...current, ...patch }))
  const efforts = effortsOf(values.kind)
  const keyOptional = values.kind === "openai_compatible"
  const keyId = `${baseId}-key`

  function submit(event: SubmitEvent) {
    event.preventDefault()
    const found = providerProblems(values, stored)
    setProblems(found)
    if (Object.keys(found).length === 0) onSubmit(values)
  }

  return (
    <form
      id={formId}
      noValidate
      onSubmit={submit}
      className="flex flex-col gap-4"
    >
      {secretKeySet ? null : <NoSecretKeyNote />}
      <Field id={`${baseId}-kind`} label="Kind">
        {stored === undefined ? (
          <Select
            items={providerKinds}
            value={values.kind}
            onValueChange={(pick) => {
              if (pick !== null && isProviderKind(pick)) {
                change({ kind: pick, defaultEffort: "" })
              }
            }}
          >
            <SelectTrigger id={`${baseId}-kind`} className="w-full narrow:h-11">
              <SelectValue />
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false} align="start">
              {providerKinds.map((kind) => (
                <SelectItem key={kind.value} value={kind.value}>
                  {kind.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <p id={`${baseId}-kind`} className="text-13">
            {kindLabel(stored.kind)}
          </p>
        )}
      </Field>
      <Field id={`${baseId}-label`} label="Name" error={problems.label}>
        <Input
          id={`${baseId}-label`}
          ref={firstInputRef}
          autoComplete="off"
          placeholder="Local vLLM"
          className="narrow:h-11"
          value={values.label}
          aria-invalid={problems.label !== undefined}
          onChange={(event) => change({ label: event.target.value })}
        />
      </Field>
      <Field id={`${baseId}-url`} label="Base URL" error={problems.baseURL}>
        <Input
          id={`${baseId}-url`}
          autoComplete="off"
          spellCheck={false}
          placeholder="http://vllm.internal:8000/v1"
          className="font-mono narrow:h-11"
          value={values.baseURL}
          aria-invalid={problems.baseURL !== undefined}
          onChange={(event) => change({ baseURL: event.target.value })}
        />
      </Field>
      <Field id={keyId} label="API key" error={problems.apiKey}>
        <Input
          id={keyId}
          type="password"
          autoComplete="off"
          spellCheck={false}
          disabled={values.clearKey}
          placeholder={
            stored?.key_set === true
              ? "Leave empty to keep the stored key"
              : "sk-..."
          }
          className="font-mono narrow:h-11"
          value={values.apiKey}
          aria-invalid={problems.apiKey !== undefined}
          onChange={(event) => change({ apiKey: event.target.value })}
        />
      </Field>
      {stored?.key_set === true && keyOptional ? (
        <div className="flex items-center gap-2">
          <Checkbox
            id={`${baseId}-clear`}
            checked={values.clearKey}
            onCheckedChange={(checked) =>
              change({
                clearKey: checked,
                apiKey: checked ? "" : values.apiKey,
              })
            }
          />
          <Label htmlFor={`${baseId}-clear`} className="text-13">
            Remove the stored key
          </Label>
        </div>
      ) : null}
      <Field id={`${baseId}-models`} label="Models" error={problems.models}>
        <Textarea
          id={`${baseId}-models`}
          spellCheck={false}
          placeholder={"llama-3.3-70b\nqwen3-32b"}
          className={cn("font-mono", "min-h-24")}
          value={values.models}
          aria-invalid={problems.models !== undefined}
          onChange={(event) => change({ models: event.target.value })}
        />
      </Field>
      <Field id={`${baseId}-effort`} label="Default effort">
        <Select
          items={[
            { value: providerDefault, label: defaultEffortLabel(values.kind) },
            ...efforts.map((effort) => ({
              value: effort,
              label: effortName(effort),
            })),
          ]}
          value={
            values.defaultEffort === "" ? providerDefault : values.defaultEffort
          }
          onValueChange={(pick) => {
            if (pick === null) return
            change({ defaultEffort: pick === providerDefault ? "" : pick })
          }}
        >
          <SelectTrigger id={`${baseId}-effort`} className="w-full narrow:h-11">
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            <SelectItem value={providerDefault}>
              {defaultEffortLabel(values.kind)}
            </SelectItem>
            {efforts.map((effort) => (
              <SelectItem key={effort} value={effort}>
                {effortName(effort)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </Field>
      {serverError === null ? null : (
        <Alert variant="destructive">
          <AlertDescription>{serverError}</AlertDescription>
        </Alert>
      )}
    </form>
  )
}
