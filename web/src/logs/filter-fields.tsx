import type { ReactNode, SyntheticEvent } from "react"
import { XIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

const typedReasons = new Set<string>(["input-change", "input-paste"])

export function SuggestBox({
  label,
  value,
  onChange,
  onEnter,
  items,
  placeholder,
  autoFocus,
  contentClassName,
}: {
  label: string
  value: string
  onChange: (next: string) => void
  onEnter?: ((event: SyntheticEvent) => void) | undefined
  items: readonly string[]
  placeholder?: string | undefined
  autoFocus?: boolean
  contentClassName?: string | undefined
}) {
  return (
    <Combobox<string>
      items={items}
      value={null}
      inputValue={value}
      onInputValueChange={(next, details) => {
        if (typedReasons.has(details.reason)) onChange(next)
      }}
      onValueChange={(item) => {
        if (item !== null) onChange(item)
      }}
    >
      <ComboboxInput
        aria-label={label}
        placeholder={placeholder}
        showTrigger={false}
        autoFocus={autoFocus}
        className="w-full"
        onKeyDown={(event) => {
          if (event.key === "Enter" && onEnter !== undefined) onEnter(event)
        }}
      />
      <ComboboxContent className={contentClassName}>
        <ComboboxEmpty>No suggestions</ComboboxEmpty>
        <ComboboxList>
          {(item: string) => (
            <ComboboxItem key={item} value={item}>
              {item}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}

export function OperatorField<Operator extends string>({
  operators,
  value,
  onChange,
}: {
  operators: readonly { value: Operator; label: string }[]
  value: Operator
  onChange: (next: Operator) => void
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label>Operator</Label>
      <Select<Operator>
        items={operators}
        value={value}
        onValueChange={(next) => {
          if (next !== null) onChange(next)
        }}
      >
        <SelectTrigger aria-label="Operator" className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent alignItemWithTrigger={false}>
          {operators.map((item) => (
            <SelectItem key={item.value} value={item.value}>
              {item.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

export function withValue(values: string[], typed: string): string[] {
  const value = typed.trim()
  return value === "" || values.includes(value) ? values : [...values, value]
}

export function ValueField({
  oneOf,
  values,
  onValuesChange,
  value,
  onChange,
  suggestions,
  placeholder,
  contentClassName,
  children,
}: {
  oneOf: boolean
  values: string[]
  onValuesChange: (next: string[]) => void
  value: string
  onChange: (next: string) => void
  suggestions: readonly string[] | null
  placeholder: string
  contentClassName?: string
  children?: ReactNode
}) {
  function addTyped(event: SyntheticEvent) {
    event.preventDefault()
    onValuesChange(withValue(values, value))
    onChange("")
  }

  return (
    <div className="flex flex-col gap-1.5">
      <Label>{oneOf ? "Values" : "Value"}</Label>
      {oneOf && values.length > 0 ? (
        <ul className="m-0 flex list-none flex-wrap gap-1 p-0">
          {values.map((item) => (
            <li key={item}>
              <Badge variant="outline" className="gap-0.5 pr-0.5">
                {item}
                <button
                  type="button"
                  aria-label={`Remove value ${item}`}
                  className="inline-flex size-4 items-center justify-center rounded-control hover:bg-muted"
                  onClick={() =>
                    onValuesChange(values.filter((other) => other !== item))
                  }
                >
                  <XIcon aria-hidden="true" />
                </button>
              </Badge>
            </li>
          ))}
        </ul>
      ) : null}
      {suggestions === null ? (
        <Input
          aria-label="Value"
          value={value}
          onChange={(event) => onChange(event.target.value)}
          placeholder={placeholder}
        />
      ) : (
        <SuggestBox
          label={oneOf ? "Add a value" : "Value"}
          value={value}
          onChange={onChange}
          onEnter={oneOf && value.trim() !== "" ? addTyped : undefined}
          items={suggestions}
          placeholder={oneOf ? "Type a value, press Enter" : placeholder}
          contentClassName={contentClassName}
        />
      )}
      {children}
    </div>
  )
}
