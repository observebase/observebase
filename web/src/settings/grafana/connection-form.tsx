import { useId, useState, type SubmitEvent, type RefObject } from "react"

import { Alert, AlertDescription } from "@/components/ui/alert"
import {
  FieldError,
  focusFirstInvalid,
  invalidProps,
} from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { cn } from "@/lib/utils"

import {
  connectionProblems,
  trimConnection,
  type ConnectionInput,
  type ConnectionProblems,
  type StoredConnection,
} from "./connection-problems"

type Props = {
  formId: string
  serverError: string | null
  onSubmit: (input: ConnectionInput) => void
  firstInputRef: RefObject<HTMLInputElement | null>
  stored?: StoredConnection
}

const empty: ConnectionInput = { name: "", url: "", token: "" }

const fields: {
  key: keyof ConnectionInput
  label: string
  placeholder: string
}[] = [
  { key: "name", label: "Name", placeholder: "Production" },
  {
    key: "url",
    label: "Grafana URL",
    placeholder: "https://grafana.example.com",
  },
  { key: "token", label: "Service account token", placeholder: "glsa_..." },
]

export function ConnectionForm({
  formId,
  serverError,
  onSubmit,
  firstInputRef,
  stored,
}: Props) {
  const baseId = useId()
  const [values, setValues] = useState<ConnectionInput>(
    stored === undefined ? empty : { ...empty, ...stored }
  )
  const [problems, setProblems] = useState<ConnectionProblems>({})

  function submit(event: SubmitEvent) {
    event.preventDefault()
    const found = connectionProblems(values, stored)
    setProblems(found)
    if (Object.keys(found).length > 0) {
      focusFirstInvalid(event.currentTarget)
      return
    }
    onSubmit(trimConnection(values))
  }

  return (
    <form
      id={formId}
      noValidate
      onSubmit={submit}
      className="flex flex-col gap-4"
    >
      {fields.map((field) => {
        const inputId = `${baseId}-${field.key}`
        const errorId = `${inputId}-error`
        const problem = problems[field.key]
        return (
          <div key={field.key} className="flex flex-col gap-1.5">
            <Label htmlFor={inputId} className="text-13 font-medium">
              {field.label}
            </Label>
            <Input
              id={inputId}
              ref={field.key === "name" ? firstInputRef : undefined}
              type={field.key === "token" ? "password" : "text"}
              autoComplete="off"
              spellCheck={false}
              placeholder={
                field.key === "token" && stored !== undefined
                  ? "Leave empty to keep the stored token"
                  : field.placeholder
              }
              className={cn("narrow:h-11", field.key !== "name" && "font-mono")}
              value={values[field.key]}
              {...invalidProps(errorId, problem ?? null)}
              onChange={(event) => {
                const next = event.target.value
                setValues((current) => ({ ...current, [field.key]: next }))
              }}
            />
            {problem === undefined ? null : (
              <FieldError id={errorId}>{problem}</FieldError>
            )}
          </div>
        )
      })}
      {serverError === null ? null : (
        <Alert variant="destructive">
          <AlertDescription>{serverError}</AlertDescription>
        </Alert>
      )}
    </form>
  )
}
