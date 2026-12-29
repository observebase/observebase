import { useId } from "react"

import { Checkbox } from "@/components/ui/checkbox"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

import type { DedupStrategy, LogsDisplay } from "./logs-model"

const dedupOptions: { value: DedupStrategy; label: string }[] = [
  { value: "none", label: "No deduplication" },
  { value: "exact", label: "Exact" },
  { value: "numbers", label: "Ignore numbers" },
  { value: "signature", label: "Ignore letters and numbers" },
]

export type ViewState = Pick<
  LogsDisplay,
  "order" | "wrap" | "showTime" | "dedup"
>

const orderOptions: { value: ViewState["order"]; label: string }[] = [
  { value: "newest", label: "Newest first" },
  { value: "oldest", label: "Oldest first" },
]

export function LogControls({
  view,
  onChange,
}: {
  view: ViewState
  onChange: (change: Partial<ViewState>) => void
}) {
  const orderId = useId()
  const dedupId = useId()
  return (
    <div
      role="toolbar"
      aria-label="Log controls"
      className="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-1 border-b border-border px-2 py-1.5"
    >
      <div className="flex items-center gap-2">
        <Label htmlFor={orderId} className="text-13 font-normal">
          Order
        </Label>
        <Select
          items={orderOptions}
          value={view.order}
          onValueChange={(order) => {
            if (order !== null) onChange({ order })
          }}
        >
          <SelectTrigger id={orderId}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            {orderOptions.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      <Label className="gap-2 text-13 font-normal">
        <Checkbox
          checked={view.wrap}
          onCheckedChange={(wrap) => onChange({ wrap })}
        />
        Wrap lines
      </Label>
      <Label className="gap-2 text-13 font-normal">
        <Checkbox
          checked={view.showTime}
          onCheckedChange={(showTime) => onChange({ showTime })}
        />
        Show time
      </Label>
      <div className="flex items-center gap-2">
        <Label htmlFor={dedupId} className="text-13 font-normal">
          Deduplication
        </Label>
        <Select
          items={dedupOptions}
          value={view.dedup}
          onValueChange={(dedup) => {
            if (dedup !== null) onChange({ dedup })
          }}
        >
          <SelectTrigger id={dedupId}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            {dedupOptions.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </div>
  )
}
