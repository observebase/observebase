import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api } from "@/api/client"
import { problemText, unwrap } from "@/api/errors"
import { agentKeys } from "@/api/keys"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

import { agentListPageQuery, type AgentListItem } from "./queries"

const listedAgents = 250
const waitHours = [1, 4, 12, 24, 72, 168]

function waitText(hours: number): string {
  if (hours % 24 === 0) {
    return hours === 24 ? "Waits a day" : `Waits ${hours / 24} days`
  }
  return hours === 1 ? "Waits an hour" : `Waits ${hours} hours`
}

function useSetRunWait() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: { id: string; hours: number }) =>
      api
        .PATCH("/agents/{id}", {
          params: { path: { id: input.id } },
          body: { run_wait_hours: input.hours },
        })
        .then(unwrap),
    onError: (error) =>
      toast.error(
        problemText(error, { fallback: "Could not change how long runs wait" })
      ),
    onSettled: () => queryClient.invalidateQueries({ queryKey: agentKeys.all }),
  })
}

type Props = {
  name: string
  kind: "mcp" | "service_account" | "a2a"
  matches: (row: AgentListItem) => boolean
}

export function RunWaitSelect({ name, kind, matches }: Props) {
  const rows = useQuery(agentListPageQuery({ kind }, 1, listedAgents)).data
  const setWait = useSetRunWait()
  const row = rows?.agents.find(matches)
  if (row === undefined || row.run_wait_hours === null) return null
  const hours = row.run_wait_hours
  const choices = [...new Set([...waitHours, hours])]
    .sort((a, b) => a - b)
    .map((value) => ({ value, label: waitText(value) }))
  return (
    <Select
      items={choices}
      value={hours}
      onValueChange={(next: number | null) => {
        if (next === null || next === hours) return
        setWait.mutate({ id: row.id, hours: next })
      }}
    >
      <SelectTrigger
        size="sm"
        aria-label={`How long runs wait for ${name}`}
        aria-busy={setWait.isPending || undefined}
        disabled={setWait.isPending}
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {choices.map((choice) => (
          <SelectItem key={choice.value} value={choice.value}>
            {choice.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
