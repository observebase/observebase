import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

import type { BlockRef } from "./discussion-model"

const noBlock = "none"

export function BlockSelect({
  id,
  label,
  noneLabel,
  optionPrefix = "",
  blocks,
  value,
  onChange,
  className,
}: {
  id?: string
  label: string
  noneLabel: string
  optionPrefix?: string
  blocks: readonly BlockRef[]
  value: string | null
  onChange: (blockId: string | null) => void
  className?: string
}) {
  const items = [
    { value: noBlock, label: noneLabel },
    ...blocks.map((block) => ({
      value: block.id,
      label: `${optionPrefix}${block.title}`,
    })),
  ]
  return (
    <Select
      items={items}
      value={value ?? noBlock}
      onValueChange={(next) => {
        if (next !== null) onChange(next === noBlock ? null : next)
      }}
    >
      <SelectTrigger id={id} size="sm" aria-label={label} className={className}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
