import type { ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { PencilIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { datasourcesQuery } from "@/datasources/queries"
import { foldersQuery } from "@/folders/queries"
import { useModelCatalogue } from "@/observebase/queries"
import { usersQuery } from "@/users/queries"
import { teamsQuery } from "@/users/teams"

import { modelText } from "./draft-edit"
import {
  BudgetEditor,
  ModelEditor,
  ReadsEditor,
  TellEditor,
  ToolsEditor,
  InstructionsEditor,
  type EditorProps,
} from "./draft-editors"
import type { CustomAgentDraft } from "./queries"
import { usdText } from "./state"

export type RowId =
  "name" | "instructions" | "reads" | "tools" | "tell" | "model" | "budget"

export type EditTarget = { row: RowId } | { trigger: number }

export type EditControls = {
  active: EditTarget | null
  frozen: boolean
  problem: string | null
  open: (target: EditTarget) => void
  cancel: () => void
  commit: EditorProps["onDone"]
}

export function isRow(target: EditTarget | null, row: RowId): boolean {
  return target !== null && "row" in target && target.row === row
}

export function EditButton({
  label,
  disabled,
  onClick,
}: {
  label: string
  disabled: boolean
  onClick: () => void
}) {
  return (
    <Button
      size="icon-xs"
      aria-label={label}
      title={label}
      disabled={disabled}
      className="text-muted-foreground"
      onClick={onClick}
    >
      <PencilIcon aria-hidden="true" />
    </Button>
  )
}

function Row({
  label,
  editLabel,
  edit,
  row,
  editor,
  children,
}: {
  label: string
  editLabel: string
  edit: EditControls | undefined
  row: RowId
  editor: ReactNode
  children: ReactNode
}) {
  if (edit !== undefined && isRow(edit.active, row)) {
    return (
      <div className="-mx-2 my-0.5 grid grid-cols-[84px_minmax(0,1fr)] items-start gap-3 rounded-card bg-muted p-2 text-13">
        <dt className="leading-6 text-muted-foreground">{label}</dt>
        <dd className="min-w-0">{editor}</dd>
      </div>
    )
  }
  return (
    <div className="grid grid-cols-[84px_minmax(0,1fr)_24px] items-start gap-3 py-1 text-13">
      <dt className="leading-6 text-muted-foreground">{label}</dt>
      <dd className="flex min-h-6 min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 wrap-anywhere">
        {children}
      </dd>
      <dd className="flex">
        {edit === undefined ? null : (
          <EditButton
            label={editLabel}
            disabled={edit.frozen}
            onClick={() => edit.open({ row })}
          />
        )}
      </dd>
    </div>
  )
}

function NotSet() {
  return <span className="leading-6 text-muted-foreground">Not set</span>
}

export function DraftRows({
  draft,
  edit,
}: {
  draft: CustomAgentDraft | null
  edit: EditControls | undefined
}) {
  const datasources = useQuery(datasourcesQuery()).data
  const folders = useQuery(foldersQuery()).data
  const users = useQuery({
    ...usersQuery(),
    enabled: draft !== null && draft.tell_user_ids.length > 0,
  }).data
  const teams = useQuery({
    ...teamsQuery(),
    enabled: draft !== null && draft.tell_team_ids.length > 0,
  }).data
  const catalogue = useModelCatalogue().data

  if (draft === null) {
    return (
      <dl className="flex flex-col">
        {["Instructions", "Reads", "Tools", "Tell", "Model", "Budget"].map(
          (label) => (
            <div
              key={label}
              className="grid grid-cols-[84px_minmax(0,1fr)_24px] items-start gap-3 py-1 text-13"
            >
              <dt className="leading-6 text-muted-foreground">{label}</dt>
              <dd className="min-h-6">
                <NotSet />
              </dd>
            </div>
          )
        )}
      </dl>
    )
  }

  const reads = [
    ...draft.datasource_uids.map((uid) => ({
      key: `datasource:${uid}`,
      name: datasources?.find((d) => d.uid === uid)?.name ?? uid,
    })),
    ...draft.folder_ids.map((id) => ({
      key: `folder:${id}`,
      name: folders?.find((f) => f.id === id)?.title ?? id,
    })),
  ]
  const tell = [
    ...draft.tell_user_ids.map((id) => ({
      key: `user:${id}`,
      name: users?.find((u) => u.id === id)?.name ?? "Unavailable",
    })),
    ...draft.tell_team_ids.map((id) => ({
      key: `team:${id}`,
      name: teams?.find((t) => t.id === id)?.name ?? "Unavailable",
    })),
  ]
  const editor = {
    draft,
    busy: edit?.frozen ?? false,
    problem: edit?.problem ?? null,
    onDone: edit?.commit ?? (() => undefined),
    onCancel: edit?.cancel ?? (() => undefined),
  }

  return (
    <dl className="flex flex-col">
      <Row
        label="Instructions"
        editLabel="Edit instructions"
        edit={edit}
        row="instructions"
        editor={<InstructionsEditor {...editor} />}
      >
        <span className="leading-normal whitespace-pre-wrap">
          {draft.instructions}
        </span>
      </Row>
      <Row
        label="Reads"
        editLabel="Edit reads"
        edit={edit}
        row="reads"
        editor={<ReadsEditor {...editor} />}
      >
        {reads.length === 0 ? (
          <span className="leading-6">Everything you can read</span>
        ) : (
          reads.map((read) => <Badge key={read.key}>{read.name}</Badge>)
        )}
      </Row>
      <Row
        label="Tools"
        editLabel="Edit tools"
        edit={edit}
        row="tools"
        editor={<ToolsEditor {...editor} />}
      >
        {draft.tools.length === 0 ? (
          <span className="leading-6">Only saving its answer</span>
        ) : (
          draft.tools.map((tool) => (
            <Badge key={tool} className="font-mono">
              {tool}
            </Badge>
          ))
        )}
      </Row>
      <Row
        label="Tell"
        editLabel="Edit tell"
        edit={edit}
        row="tell"
        editor={<TellEditor {...editor} />}
      >
        {tell.length === 0 ? (
          <span className="leading-6">No one</span>
        ) : (
          tell.map((who) => <Badge key={who.key}>{who.name}</Badge>)
        )}
      </Row>
      <Row
        label="Model"
        editLabel="Edit model"
        edit={edit}
        row="model"
        editor={<ModelEditor {...editor} />}
      >
        <span className="leading-6">
          {modelText(draft, catalogue?.models ?? [])}
        </span>
      </Row>
      <Row
        label="Budget"
        editLabel="Edit budget"
        edit={edit}
        row="budget"
        editor={<BudgetEditor {...editor} />}
      >
        <span className="leading-6">
          {usdText(draft.cost_cap_usd)} a run, {usdText(draft.monthly_cap_usd)}{" "}
          a month
        </span>
      </Row>
    </dl>
  )
}
