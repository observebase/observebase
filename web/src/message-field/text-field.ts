import type { RefObject } from "react"

export type TextField = HTMLElement &
  Pick<
    HTMLTextAreaElement,
    | "value"
    | "selectionStart"
    | "selectionEnd"
    | "disabled"
    | "form"
    | "setSelectionRange"
  >

export type TextFieldRef = RefObject<TextField | null>

export type FieldKeyEvent = Pick<
  KeyboardEvent,
  | "key"
  | "shiftKey"
  | "altKey"
  | "ctrlKey"
  | "metaKey"
  | "preventDefault"
  | "stopPropagation"
> & { nativeEvent: { isComposing: boolean } }
