import { type ReactNode, type RefObject } from "react"

import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { cn } from "@/lib/utils"

import { type FormValues, type Problems } from "./draft"
import { intoElementRef } from "./element-ref"

export type SectionProps = {
  baseId: string
  values: FormValues
  problems: Problems
  onChange: (change: Partial<FormValues>) => void
}

export function Field({
  id,
  label,
  hint,
  error,
  children,
}: {
  id: string
  label: string
  hint?: string | undefined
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
      {hint === undefined ? null : (
        <p id={`${id}-hint`} className="text-xs text-muted-foreground">
          {hint}
        </p>
      )}
    </div>
  )
}

export function describedBy(id: string, error?: string, hint?: string) {
  const ids = [
    error === undefined ? null : `${id}-error`,
    hint === undefined ? null : `${id}-hint`,
  ].filter((entry) => entry !== null)
  return ids.length === 0 ? undefined : ids.join(" ")
}

export function TextField({
  baseId,
  name,
  label,
  value,
  onValue,
  problems,
  path,
  placeholder,
  mono = true,
  inputRef,
  disabled,
}: {
  baseId: string
  name: string
  label: string
  value: string
  onValue: (value: string) => void
  problems: Problems
  path: string
  placeholder?: string
  mono?: boolean
  inputRef?: RefObject<HTMLElement | null> | undefined
  disabled?: boolean
}) {
  const id = `${baseId}-${name}`
  const error = problems[path]
  return (
    <Field id={id} label={label} error={error}>
      <Input
        id={id}
        ref={intoElementRef(inputRef)}
        autoComplete="off"
        spellCheck={false}
        disabled={disabled}
        placeholder={placeholder}
        className={cn("narrow:h-11", mono && "font-mono")}
        value={value}
        aria-invalid={error !== undefined}
        aria-describedby={describedBy(id, error)}
        onChange={(event) => onValue(event.target.value)}
      />
    </Field>
  )
}
