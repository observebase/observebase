import { useId } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  BotIcon,
  CalendarClockIcon,
  GaugeIcon,
  LoaderCircleIcon,
  PlusIcon,
  ZapIcon,
} from "lucide-react"

import { Alert, AlertDescription } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { datasourcesQuery } from "@/datasources/queries"
import { foldersQuery } from "@/folders/queries"
import { useModelCatalogue } from "@/observebase/queries"
import { namedZone } from "@/lib/time"
import { usersQuery } from "@/users/queries"
import { teamsQuery } from "@/users/teams"
import { cn } from "@/lib/utils"

import {
  BacktestChart,
  BacktestNotes,
  backtestSummary,
} from "./backtest-result"
import {
  rowLabel,
  rowMark,
  rowValue,
  unchangedRows,
  type ChangeRow,
  type Item,
  type RowValue,
} from "./change-rows"
import { modelText, triggerEdit } from "./draft-edit"
import {
  BudgetEditor,
  ModelEditor,
  NameEditor,
  ReadsEditor,
  TellEditor,
  ToolsEditor,
  InstructionsEditor,
  type EditorProps,
} from "./draft-editors"
import { useEditControls } from "./draft-panel"
import {
  EditButton,
  isRow,
  type EditControls,
  type EditTarget,
  type RowId,
} from "./draft-rows"
import { TriggerEditor } from "./draft-trigger-editor"
import type { EditCustomAgentDraft, CustomAgentDraft } from "./queries"
import type { CreateTrigger } from "./triggers"
import { Muted } from "./section"
import { budgetText } from "./state"
import { triggerSentence } from "./trigger-text"

type Change = NonNullable<CustomAgentDraft["change"]>

const markClass = {
  "+": "text-status-ok",
  "-": "text-status-critical",
  "~": "text-primary",
} as const

const triggerIcon = {
  event: ZapIcon,
  rule: GaugeIcon,
  schedule: CalendarClockIcon,
} as const

const hourlyTrigger: CreateTrigger = {
  kind: "schedule",
  schedule: { cron: "0 * * * *", time_zone: namedZone("browser") },
}

const rowIds: Record<Exclude<ChangeRow["field"], "trigger">, RowId> = {
  name: "name",
  instructions: "instructions",
  reads: "reads",
  tools: "tools",
  tell: "tell",
  model: "model",
  budget: "budget",
}

function FieldEditor({
  field,
  ...props
}: { field: Exclude<ChangeRow["field"], "trigger"> } & EditorProps) {
  switch (field) {
    case "name":
      return <NameEditor {...props} />
    case "instructions":
      return <InstructionsEditor {...props} />
    case "reads":
      return <ReadsEditor {...props} />
    case "tools":
      return <ToolsEditor {...props} />
    case "tell":
      return <TellEditor {...props} />
    case "model":
      return <ModelEditor {...props} />
    case "budget":
      return <BudgetEditor {...props} />
  }
}

function useItemLabel(
  draft: CustomAgentDraft,
  change: Change
): (field: string, key: string) => string {
  const needsTell =
    change.rows.some((row) => row.field === "tell") ||
    draft.tell_user_ids.length + draft.tell_team_ids.length > 0
  const datasources = useQuery(datasourcesQuery()).data
  const folders = useQuery(foldersQuery()).data
  const users = useQuery({ ...usersQuery(), enabled: needsTell }).data
  const teams = useQuery({ ...teamsQuery(), enabled: needsTell }).data
  return (field, key) => {
    if (field === "tools") return key
    const at = key.indexOf(":")
    const kind = key.slice(0, at)
    const id = key.slice(at + 1)
    switch (kind) {
      case "datasource":
        return datasources?.find((d) => d.uid === id)?.name ?? id
      case "folder":
        return folders?.find((f) => f.id === id)?.title ?? id
      case "user":
        return users?.find((u) => u.id === id)?.name ?? "Unavailable"
      default:
        return teams?.find((t) => t.id === id)?.name ?? "Unavailable"
    }
  }
}

function Chip({
  item,
  label,
  mono,
}: {
  item: Item
  label: string
  mono: boolean
}) {
  if (item.status === "added") {
    return (
      <Badge variant="accent" className={cn(mono && "font-mono")}>
        + {label}
      </Badge>
    )
  }
  return (
    <Badge
      className={cn(
        mono && "font-mono",
        item.status === "removed"
          ? "text-muted-foreground line-through"
          : "text-foreground"
      )}
    >
      {label}
    </Badge>
  )
}

function Value({
  value,
  state,
  label,
  folderTitle,
  models,
}: {
  value: RowValue
  state: ChangeRow["state"]
  label: (field: string, key: string) => string
  folderTitle: (id: string) => string
  models: readonly { id: string; label: string }[]
}) {
  switch (value.field) {
    case "name":
    case "instructions":
      return <span className="leading-6 whitespace-pre-wrap">{value.text}</span>
    case "reads":
    case "tools":
    case "tell":
      return value.items.length === 0 ? (
        <span className="leading-6 text-muted-foreground">None</span>
      ) : (
        value.items.map((item) => (
          <Chip
            key={item.key}
            item={item}
            label={label(value.field, item.key)}
            mono={value.field === "tools"}
          />
        ))
      )
    case "model":
      return <span className="leading-6">{modelText(value, models)}</span>
    case "budget":
      return (
        <span className="leading-6">
          {budgetText(value.costCapUsd, value.monthlyCapUsd)}
        </span>
      )
    case "trigger": {
      const Icon = triggerIcon[value.trigger.kind]
      return (
        <span
          className={cn(
            "inline-flex items-center gap-1.5 leading-6",
            state === "removed" && "text-muted-foreground line-through"
          )}
        >
          <Icon
            aria-hidden="true"
            className="size-3.5 flex-none text-muted-foreground"
          />
          {triggerSentence(value.trigger, folderTitle)}
        </span>
      )
    }
  }
}

type RowProps = {
  row: ChangeRow
  kept?: boolean
  draft: CustomAgentDraft
  edit: EditControls
  label: (field: string, key: string) => string
  folderTitle: (id: string) => string
  models: readonly { id: string; label: string }[]
}

function targetOf(row: ChangeRow): EditTarget | null {
  if (row.field !== "trigger") return { row: rowIds[row.field] }
  return row.trigger_index === null ? null : { trigger: row.trigger_index }
}

function isEdited(active: EditTarget | null, row: ChangeRow): boolean {
  if (row.field !== "trigger") return isRow(active, rowIds[row.field])
  return (
    row.trigger_index !== null &&
    active !== null &&
    "trigger" in active &&
    active.trigger === row.trigger_index
  )
}

function EditedRow({
  row,
  value,
  draft,
  edit,
}: Pick<RowProps, "row" | "draft" | "edit"> & { value: RowValue }) {
  const { trigger_index: triggerIndex } = row
  const editorProps = {
    draft,
    busy: edit.frozen,
    problem: edit.problem,
    onDone: edit.commit,
    onCancel: edit.cancel,
  }
  return (
    <div className="-mx-2 my-0.5 grid grid-cols-[76px_minmax(0,1fr)] items-start gap-2 rounded-card bg-muted p-2 text-13">
      <span className="leading-6 text-muted-foreground">
        {rowLabel[row.field]}
      </span>
      <div className="min-w-0">
        {row.field !== "trigger" ? (
          <FieldEditor field={row.field} {...editorProps} />
        ) : value.field === "trigger" && triggerIndex !== null ? (
          <TriggerEditor
            trigger={value.trigger}
            datasourceUids={draft.datasource_uids}
            busy={edit.frozen}
            problem={edit.problem}
            onCancel={edit.cancel}
            onDone={(next) =>
              edit.commit(
                next === null
                  ? null
                  : triggerEdit(draft.triggers, triggerIndex, next)
              )
            }
          />
        ) : null}
      </div>
    </div>
  )
}

function Row({
  row,
  draft,
  edit,
  label,
  folderTitle,
  models,
  kept = false,
}: RowProps) {
  const value = rowValue(row)
  if (value === null) return null
  if (isEdited(edit.active, row)) {
    return <EditedRow row={row} value={value} draft={draft} edit={edit} />
  }
  const name = rowLabel[row.field]
  const target = row.state === "removed" ? null : targetOf(row)
  return (
    <div className="grid grid-cols-[16px_76px_minmax(0,1fr)_24px] items-start gap-2 py-1.5 text-13">
      <span
        aria-hidden="true"
        className={cn(
          "font-mono leading-6 font-semibold",
          markClass[rowMark[row.state]]
        )}
      >
        {kept ? null : rowMark[row.state]}
      </span>
      <span className="leading-6 text-muted-foreground">{name}</span>
      <div className="flex min-h-6 min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 wrap-anywhere">
        <Value
          value={value}
          state={row.state}
          label={label}
          folderTitle={folderTitle}
          models={models}
        />
      </div>
      <div className="flex">
        {target === null ? null : (
          <EditButton
            label={`Edit ${name.toLowerCase()}`}
            disabled={edit.frozen}
            onClick={() => edit.open(target)}
          />
        )}
      </div>
    </div>
  )
}

function Backtests({
  rows,
  draft,
  edit,
  folderTitle,
}: {
  rows: readonly ChangeRow[]
  draft: CustomAgentDraft
  edit: EditControls
  folderTitle: (id: string) => string
}) {
  const added = rows.filter(
    (row) =>
      row.field === "trigger" &&
      row.state === "added" &&
      row.trigger_index !== null
  )
  if (added.length === 0) return null
  return (
    <ul className="mt-2 flex flex-col border-t">
      {added.map((row) => {
        const index = row.trigger_index
        const value = rowValue(row)
        if (index === null || value === null || value.field !== "trigger") {
          return null
        }
        const result = draft.backtests?.find(
          (item) => item.trigger_index === index
        )
        const Icon = triggerIcon[value.trigger.kind]
        const replay = result?.backtest ?? null
        return (
          <li key={index} className="flex flex-col gap-1 py-2">
            <div className="flex items-center gap-2.5">
              <Icon
                aria-hidden="true"
                className="size-4 flex-none text-muted-foreground"
              />
              <div className="min-w-0 flex-1">
                <div className="text-13 wrap-anywhere">
                  {triggerSentence(value.trigger, folderTitle)}
                </div>
                <div role="status" className="text-xs text-muted-foreground">
                  {replay !== null
                    ? backtestSummary(replay)
                    : result !== undefined && result.problem !== null
                      ? `Could not replay this trigger: ${result.problem}`
                      : null}
                </div>
              </div>
              {replay !== null && replay.kind === "rule" ? (
                <BacktestChart
                  result={replay}
                  className="block h-6 w-16 flex-none"
                />
              ) : null}
              <EditButton
                label="Edit trigger"
                disabled={edit.frozen}
                onClick={() => edit.open({ trigger: index })}
              />
            </div>
            {replay === null ? null : <BacktestNotes result={replay} />}
          </li>
        )
      })}
    </ul>
  )
}

function CardTitle({
  id,
  agentName,
  change,
}: {
  id: string
  agentName: string
  change: Change
}) {
  return (
    <div className="flex items-center gap-2.5">
      <span
        aria-hidden="true"
        className="grid size-7 flex-none place-items-center rounded-full bg-primary-container text-on-primary-container"
      >
        <BotIcon className="size-3.5" />
      </span>
      <div className="min-w-0 flex-1">
        <h3 id={id} className="text-[15px] font-semibold wrap-anywhere">
          Modify {agentName}
        </h3>
        <p className="text-xs text-muted-foreground">
          Version {change.from_version} to {change.to_version} · not applied
        </p>
      </div>
    </div>
  )
}

function CardActions({
  busy,
  applying,
  appliable,
  onApply,
  onDiscard,
}: {
  busy: boolean
  applying: boolean
  appliable: boolean
  onApply: () => void
  onDiscard: () => void
}) {
  return (
    <div className="mt-2.5 flex gap-2">
      <Button
        disabled={busy || !appliable}
        aria-busy={applying}
        onClick={onApply}
      >
        {applying ? (
          <LoaderCircleIcon
            aria-hidden="true"
            className="motion-safe:animate-spin"
          />
        ) : null}
        Apply
      </Button>
      <span className="flex-1" />
      <Button variant="ghost" disabled={busy} onClick={onDiscard}>
        Discard
      </Button>
    </div>
  )
}

export function ChangeCard({
  agentName,
  draft,
  change,
  drafting,
  applying,
  stale,
  problem,
  headless = false,
  opening,
  onEdit,
  onApply,
  onDiscard,
}: {
  agentName: string
  draft: CustomAgentDraft
  change: Change
  drafting: boolean
  applying: boolean
  stale: boolean
  problem: string | null
  headless?: boolean
  opening?: EditTarget
  onEdit: (edit: EditCustomAgentDraft) => Promise<string | null>
  onApply: () => void
  onDiscard: () => void
}) {
  const titleId = useId()
  const folders = useQuery(foldersQuery()).data
  const models = useModelCatalogue().data?.models ?? []
  const label = useItemLabel(draft, change)
  const edit = useEditControls(
    onEdit,
    draft.number,
    drafting || applying,
    opening
  )
  const folderTitle = (id: string) =>
    folders?.find((f) => f.id === id)?.title ?? id
  const busy = drafting || applying || edit.frozen
  const shownProblem = problem ?? (edit.active === null ? edit.problem : null)
  return (
    <section
      aria-labelledby={headless ? undefined : titleId}
      aria-label={headless ? `Modify ${agentName}` : undefined}
      className="flex flex-col rounded-card border bg-card px-4 py-3.5"
    >
      {headless ? null : (
        <CardTitle id={titleId} agentName={agentName} change={change} />
      )}
      {shownProblem === null ? null : (
        <Alert variant="destructive" className="mt-2">
          <AlertDescription>{shownProblem}</AlertDescription>
        </Alert>
      )}
      <div className={cn("flex flex-col", !headless && "mt-1.5")}>
        {change.rows.map((row) => (
          <Row
            key={`${row.field}:${row.trigger_id ?? row.trigger_index ?? ""}`}
            row={row}
            draft={draft}
            edit={edit}
            label={label}
            folderTitle={folderTitle}
            models={models}
          />
        ))}
      </div>
      <Backtests
        rows={change.rows}
        draft={draft}
        edit={edit}
        folderTitle={folderTitle}
      />
      <div className="mt-1.5 flex flex-col border-t pt-1.5">
        {unchangedRows(draft, change.rows).map((row) => (
          <Row
            key={`${row.field}:${row.trigger_index ?? ""}`}
            kept
            row={row}
            draft={draft}
            edit={edit}
            label={label}
            folderTitle={folderTitle}
            models={models}
          />
        ))}
        <div className="pt-1.5">
          <Button
            variant="ghost"
            size="sm"
            disabled={busy}
            onClick={() =>
              edit.commit({ triggers: [...draft.triggers, hourlyTrigger] })
            }
          >
            <PlusIcon aria-hidden="true" />
            Add trigger
          </Button>
        </div>
      </div>
      {draft.left_out.length === 0 ? null : (
        <Muted>Left out: {draft.left_out.join(", ")}</Muted>
      )}
      <CardActions
        busy={busy}
        applying={applying}
        appliable={!stale && change.rows.length > 0}
        onApply={onApply}
        onDiscard={onDiscard}
      />
    </section>
  )
}
