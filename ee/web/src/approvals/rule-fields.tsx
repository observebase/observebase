import { useId, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { mcpSourcesPageQuery } from "@/datasources/mcp-sources/queries"
import { ChipPicker } from "@/studio/draft-pickers"
import { teamsQuery } from "@/users/teams"

import type { ApprovalRule } from "./queries"

const maxApprovers = 10
const mostSources = 100
const everySource = "*"

type Option = { value: string; label: string }

const toolOptions: Option[] = [
  { value: "all", label: "Every tool that writes" },
  { value: "destructive", label: "Only tools marked destructive" },
]

const approverOptions: Option[] = Array.from(
  { length: maxApprovers },
  (_, i) => ({
    value: String(i + 1),
    label: i === 0 ? "1 user" : `${i + 1} users`,
  })
)

export function RuleFields({
  name,
  rule,
  onChange,
  onRemove,
}: {
  name: string
  rule: ApprovalRule
  onChange: (next: ApprovalRule) => void
  onRemove: () => void
}) {
  const nameId = useId()
  const requesterId = useId()
  const sources = useQuery(mcpSourcesPageQuery(1, mostSources)).data
    ?.mcp_sources
  const teams = useQuery(teamsQuery()).data
  const sourceOptions: Option[] = [
    { value: everySource, label: "Every MCP source" },
    ...(sources ?? []).map((s) => ({ value: s.uid, label: s.name })),
  ]
  if (
    rule.source !== null &&
    !sourceOptions.some((o) => o.value === rule.source)
  ) {
    sourceOptions.push({ value: rule.source, label: rule.source })
  }
  const known = new Set(teams?.map((team) => team.id))
  const groupChoices = [
    ...(teams ?? []).map((team) => ({ key: team.id, label: team.name })),
    ...rule.user_group_ids
      .filter((id) => !known.has(id))
      .map((key) => ({
        key,
        label: teams === undefined ? "User group" : "Deleted user group",
      })),
  ]
  return (
    <div role="group" aria-labelledby={nameId} className="flex flex-col gap-3">
      <div className="flex items-center justify-between gap-4">
        <h4 id={nameId} className="text-13 font-medium">
          {name}
        </h4>
        <Button
          variant="ghost"
          size="sm"
          className="narrow:h-11"
          aria-label={`Remove ${name.toLowerCase()}`}
          onClick={onRemove}
        >
          Remove
        </Button>
      </div>
      <Row
        label="Covers"
        note={
          rule.only_destructive
            ? "A tool that its server does not mark is not covered, even if it can delete."
            : undefined
        }
      >
        <OptionSelect
          label="MCP source"
          options={sourceOptions}
          value={rule.source ?? everySource}
          onChange={(value) =>
            onChange({ ...rule, source: value === everySource ? null : value })
          }
        />
        <OptionSelect
          label="Tools"
          options={toolOptions}
          value={rule.only_destructive ? "destructive" : "all"}
          onChange={(value) =>
            onChange({ ...rule, only_destructive: value === "destructive" })
          }
        />
      </Row>
      <Row label="Approvals needed">
        <OptionSelect
          label="Approvals needed"
          options={approverOptions}
          value={String(rule.approvers)}
          onChange={(value) => onChange({ ...rule, approvers: Number(value) })}
        />
      </Row>
      <Row
        label="From user groups"
        note={
          rule.user_group_ids.length === 0
            ? "Empty: every user who may approve counts."
            : "Only members of these user groups count."
        }
      >
        <ChipPicker
          label="User groups"
          choices={groupChoices}
          value={rule.user_group_ids}
          onChange={(user_group_ids) => onChange({ ...rule, user_group_ids })}
        />
      </Row>
      <div className="flex min-h-8 items-center gap-2 narrow:min-h-11">
        <Checkbox
          id={requesterId}
          checked={rule.not_requester}
          onCheckedChange={(not_requester) =>
            onChange({ ...rule, not_requester })
          }
        />
        <Label htmlFor={requesterId} className="narrow:min-h-11">
          The approval of the user who asked for the action does not count
        </Label>
      </div>
      {rule.not_requester ? (
        <p className="text-xs text-muted-foreground">
          An action asked for with a service account&apos;s API key names no
          user, so nobody is left out there.
        </p>
      ) : null}
    </div>
  )
}

function Row({
  label,
  note,
  children,
}: {
  label: string
  note?: string | undefined
  children: ReactNode
}) {
  return (
    <div className="flex flex-wrap items-start gap-x-4 gap-y-1">
      <span className="w-[200px] flex-none py-1.5 text-13 text-muted-foreground narrow:w-full narrow:py-0">
        {label}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <div className="flex flex-wrap gap-2">{children}</div>
        {note === undefined ? null : (
          <p className="text-xs text-muted-foreground">{note}</p>
        )}
      </div>
    </div>
  )
}

function OptionSelect({
  label,
  options,
  value,
  onChange,
}: {
  label: string
  options: Option[]
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Select
      items={options}
      value={value}
      onValueChange={(next: string | null) => {
        if (next !== null) onChange(next)
      }}
    >
      <SelectTrigger
        aria-label={label}
        className="min-w-48 narrow:h-11 narrow:w-full"
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {options.map((option) => (
          <SelectItem key={option.value} value={option.value}>
            {option.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
