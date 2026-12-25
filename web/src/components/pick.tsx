import type { ReactNode } from "react"

import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { cn } from "@/lib/utils"

export type Item<T extends string> = { value: T; label: string }

export function Pick<T extends string>({
  label,
  value,
  items,
  onChange,
  className = "min-w-40",
}: {
  label: string
  value: T
  items: readonly Item<T>[]
  onChange: (next: T) => void
  className?: string
}) {
  return (
    <Select
      items={items}
      value={value}
      onValueChange={(next: string | null) => {
        const chosen = items.find((item) => item.value === next)
        if (chosen !== undefined) onChange(chosen.value)
      }}
    >
      <SelectTrigger
        aria-label={label}
        className={cn(className, "bg-background")}
      >
        <SelectValue placeholder={label} />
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

export function Field({
  label,
  children,
}: {
  label: string
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-1">
      <span className="text-xs text-muted-foreground">{label}</span>
      {children}
    </div>
  )
}
