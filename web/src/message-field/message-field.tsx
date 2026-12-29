import {
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  type ComponentType,
  type RefObject,
} from "react"

import { composerTextareaClass } from "@/conversation/composer-parts"
import { followScroll, TokenMirror } from "@/conversation/token-mirror"
import { cn } from "@/lib/utils"

import type { FieldPlace, MessageFieldProps } from "./field-props"
import type { TextField } from "./text-field"
import { startLoadingRichField, useLoadedRichField } from "./rich-field-ready"

const noMarks: NonNullable<MessageFieldProps["marks"]> = []

function PlainField({
  field,
  label,
  value,
  onChange,
  onKeyDown,
  onCaret,
  onClick,
  onBlur,
  marks = noMarks,
  placeholder,
  rows = 1,
  readOnly,
  disabled,
  invalid,
  enterKeyHint,
  attributes,
  textClassName,
  heightClassName,
  fill,
  onLeave,
}: MessageFieldProps & { onLeave: (place: FieldPlace | null) => void }) {
  const mirror = useRef<HTMLDivElement | null>(null)
  const textarea = useRef<HTMLTextAreaElement | null>(null)
  const leave = useRef(onLeave)
  useImperativeHandle<TextField | null, TextField | null>(
    field,
    () => textarea.current,
    []
  )
  useLayoutEffect(() => {
    const element = textarea.current
    const left = leave.current
    return () => {
      if (element === null) return
      left(
        document.activeElement === element
          ? { start: element.selectionStart, end: element.selectionEnd }
          : null
      )
    }
  }, [])
  return (
    <>
      <TokenMirror
        mirror={mirror}
        field={field}
        text={value}
        marks={marks}
        className={textClassName}
      />
      <textarea
        ref={textarea}
        aria-label={label}
        value={value}
        rows={rows}
        placeholder={placeholder}
        readOnly={readOnly}
        disabled={disabled}
        aria-invalid={invalid === true || undefined}
        {...attributes}
        enterKeyHint={enterKeyHint}
        className={cn(
          composerTextareaClass,
          textClassName,
          heightClassName,
          fill === true && "h-full max-h-none"
        )}
        onChange={({ target }) => {
          onChange(target.value, target.selectionStart)
          onCaret?.(target.selectionEnd)
        }}
        onSelect={(event) => onCaret?.(event.currentTarget.selectionEnd)}
        onScroll={(event) => followScroll(mirror.current, event.currentTarget)}
        onClick={(event) => onClick?.(event.currentTarget.selectionStart)}
        onBlur={onBlur}
        onKeyDown={onKeyDown}
      />
    </>
  )
}

type RichFieldProps = MessageFieldProps & {
  place: RefObject<FieldPlace | null>
}

function LoadedField({
  Field,
  ...props
}: RichFieldProps & { Field: ComponentType<RichFieldProps> }) {
  return <Field {...props} />
}

export function MessageField(props: MessageFieldProps) {
  const place = useRef<FieldPlace | null>(null)
  const RichField = useLoadedRichField()
  useEffect(startLoadingRichField, [])
  const { autoFocus = false, field } = props
  useEffect(() => {
    if (!autoFocus) return
    const element = field.current
    if (element === null) return
    element.focus()
    element.setSelectionRange(element.value.length, element.value.length)
  }, [autoFocus, field])
  if (RichField === null) {
    return (
      <PlainField
        {...props}
        onLeave={(left) => {
          place.current = left
        }}
      />
    )
  }
  return <LoadedField {...props} Field={RichField} place={place} />
}
