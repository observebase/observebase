import type { AriaAttributes } from "react"

import type { Mark } from "@/conversation/tokens"

import type { FieldKeyEvent, TextFieldRef } from "./text-field"

export type FieldPlace = { start: number; end: number }

export type MessageFieldProps = {
  field: TextFieldRef
  label: string
  value: string
  onChange: (value: string, caret: number) => void
  onKeyDown?: (event: FieldKeyEvent) => void
  onCaret?: (caret: number) => void
  onClick?: (caret: number) => void
  onBlur?: () => void
  marks?: readonly Mark[]
  placeholder?: string
  rows?: number
  readOnly?: boolean
  disabled?: boolean
  invalid?: boolean
  autoFocus?: boolean
  enterKeyHint?: "enter" | "send"
  attributes?: Pick<
    AriaAttributes,
    | "aria-describedby"
    | "aria-controls"
    | "aria-activedescendant"
    | "aria-autocomplete"
  >
  textClassName: string
  heightClassName: string
  fill?: boolean
}
