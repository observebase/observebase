import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

import { useSetGrantMode } from "./queries"
import { modeChoices, type GrantMode } from "./rows"

type Props = { grantId: string; mode: GrantMode; name: string }

export function ModeSelect({ grantId, mode, name }: Props) {
  const setMode = useSetGrantMode()
  return (
    <Select
      items={modeChoices}
      value={mode}
      onValueChange={(next: GrantMode | null) => {
        if (next === null || next === mode) return
        setMode.mutate({ id: grantId, mode: next })
      }}
    >
      <SelectTrigger
        size="sm"
        aria-label={`Mode for ${name}`}
        aria-busy={setMode.isPending || undefined}
        disabled={setMode.isPending}
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {modeChoices.map((choice) => (
          <SelectItem key={choice.value} value={choice.value}>
            {choice.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
