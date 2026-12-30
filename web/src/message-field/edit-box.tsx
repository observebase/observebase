import { useId, type ReactNode } from "react"

import { Button } from "@/components/ui/button"
import { useCoarsePointer } from "@/lib/coarse-pointer"
import { isModEnter, sendsOnEnter } from "@/lib/shortcuts"
import { cn } from "@/lib/utils"

import { messageBoxClass } from "./box-class"
import { MessageField } from "./message-field"
import type { FieldKeyEvent, TextFieldRef } from "./text-field"

type FieldProps = Parameters<typeof MessageField>[0]

export function EditBox({
  field,
  label,
  formLabel,
  value,
  marks,
  busy,
  problem,
  canSave = true,
  className,
  actions,
  onChange,
  onSave,
  onClose,
}: {
  field: TextFieldRef
  label: string
  formLabel: string
  value: string
  marks?: FieldProps["marks"]
  busy: boolean
  problem: string | null
  canSave?: boolean
  className?: string
  actions?: ReactNode
  onChange: FieldProps["onChange"]
  onSave: () => void
  onClose: () => void
}) {
  const problemId = useId()
  const coarse = useCoarsePointer()

  function save() {
    if (!busy && canSave) onSave()
  }

  function close() {
    if (!busy) onClose()
  }

  function onKeyDown(event: FieldKeyEvent, inField: boolean) {
    if (event.key === "Escape") {
      event.preventDefault()
      event.stopPropagation()
      close()
    } else if (
      (isModEnter(event) && !event.nativeEvent.isComposing) ||
      (inField && sendsOnEnter(event, coarse))
    ) {
      event.preventDefault()
      event.stopPropagation()
      save()
    }
  }

  return (
    <form
      aria-label={formLabel}
      className={cn("flex max-w-full flex-col gap-2", className)}
      onSubmit={(event) => {
        event.preventDefault()
        save()
      }}
      onKeyDown={(event) => onKeyDown(event, false)}
    >
      <div className={messageBoxClass}>
        <MessageField
          field={field}
          label={label}
          value={value}
          rows={2}
          autoFocus
          readOnly={busy}
          invalid={problem !== null}
          {...(marks === undefined ? {} : { marks })}
          attributes={problem === null ? {} : { "aria-describedby": problemId }}
          onChange={onChange}
          onKeyDown={(event) => onKeyDown(event, true)}
          textClassName="px-3 py-2 text-sm leading-[1.55]"
          heightClassName="max-h-64"
        />
      </div>
      {problem === null ? null : (
        <p id={problemId} role="alert" className="text-xs text-status-critical">
          {problem}
        </p>
      )}
      <div className="flex flex-wrap items-center justify-end gap-2">
        {actions}
        <Button
          type="button"
          variant="ghost"
          size="sm"
          aria-disabled={busy || undefined}
          onClick={close}
        >
          Cancel
        </Button>
        <Button
          type="submit"
          size="sm"
          disabled={!canSave}
          aria-disabled={busy || undefined}
          aria-busy={busy || undefined}
        >
          Save
        </Button>
      </div>
    </form>
  )
}
