import { useEffect, useRef, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { LoaderCircleIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Input } from "@/components/ui/input"
import { Textarea } from "@/components/ui/textarea"
import { UnitInput } from "@/components/ui/unit-input"
import { datasourcesQuery } from "@/datasources/queries"
import { foldersQuery } from "@/folders/queries"
import { useModelCatalogue } from "@/observebase/queries"
import { usersQuery } from "@/users/queries"
import { teamsQuery } from "@/users/teams"

import {
  budgetEdit,
  modelEdit,
  pickKey,
  readsEdit,
  readsOf,
  sameKeys,
  serverDefaultModel,
  tellEdit,
  tellOf,
} from "./draft-edit"
import { ChipPicker } from "./draft-pickers"
import {
  customAgentToolsQuery,
  type EditCustomAgentDraft,
  type CustomAgentDraft,
} from "./queries"

export type EditorProps = {
  draft: CustomAgentDraft
  busy: boolean
  problem: string | null
  onDone: (patch: EditCustomAgentDraft | null) => void
  onCancel: () => void
}

export function EditorFrame({
  children,
  problem,
  busy,
  canDone = true,
  onDone,
  onCancel,
}: {
  children: ReactNode
  problem: string | null
  busy: boolean
  canDone?: boolean
  onDone: () => void
  onCancel: () => void
}) {
  const frame = useRef<HTMLDivElement>(null)
  useEffect(() => {
    frame.current
      ?.querySelector<HTMLElement>("input, textarea, button")
      ?.focus()
  }, [])
  return (
    <div ref={frame} className="flex w-full flex-col gap-2">
      {children}
      {problem === null ? null : (
        <p role="alert" className="text-xs text-status-critical">
          {problem}
        </p>
      )}
      <div className="flex gap-1.5">
        <Button
          size="sm"
          disabled={busy || !canDone}
          aria-busy={busy}
          onClick={onDone}
        >
          {busy ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="motion-safe:animate-spin"
            />
          ) : null}
          Done
        </Button>
        <Button size="sm" variant="ghost" disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </div>
  )
}

export function NameEditor({
  draft,
  busy,
  problem,
  onDone,
  onCancel,
}: EditorProps) {
  const [text, setText] = useState(draft.name)
  const trimmed = text.trim()
  return (
    <EditorFrame
      problem={problem}
      busy={busy}
      canDone={trimmed !== ""}
      onCancel={onCancel}
      onDone={() => onDone(trimmed === draft.name ? null : { name: trimmed })}
    >
      <Input
        aria-label="Name"
        value={text}
        className="bg-background"
        onChange={(event) => setText(event.target.value)}
      />
    </EditorFrame>
  )
}

export function InstructionsEditor({
  draft,
  busy,
  problem,
  onDone,
  onCancel,
}: EditorProps) {
  const [text, setText] = useState(draft.instructions)
  const trimmed = text.trim()
  return (
    <EditorFrame
      problem={problem}
      busy={busy}
      canDone={trimmed !== ""}
      onCancel={onCancel}
      onDone={() =>
        onDone(
          trimmed === draft.instructions.trim()
            ? null
            : { instructions: trimmed }
        )
      }
    >
      <Textarea
        aria-label="What to watch and when to report"
        rows={4}
        value={text}
        className="bg-background"
        onChange={(event) => setText(event.target.value)}
      />
    </EditorFrame>
  )
}

export function ReadsEditor({
  draft,
  busy,
  problem,
  onDone,
  onCancel,
}: EditorProps) {
  const datasources = useQuery(datasourcesQuery()).data
  const folders = useQuery(foldersQuery()).data
  const [keys, setKeys] = useState(() => readsOf(draft))
  return (
    <EditorFrame
      problem={problem}
      busy={busy}
      onCancel={onCancel}
      onDone={() =>
        onDone(sameKeys(keys, readsOf(draft)) ? null : readsEdit(keys))
      }
    >
      <ChipPicker
        label="Reads"
        value={keys}
        onChange={setKeys}
        choices={[
          ...(datasources ?? []).map((d) => ({
            key: pickKey("datasource", d.uid),
            label: d.name,
          })),
          ...(folders ?? []).map((f) => ({
            key: pickKey("folder", f.id),
            label: f.title,
          })),
        ]}
      />
    </EditorFrame>
  )
}

export function ToolsEditor({
  draft,
  busy,
  problem,
  onDone,
  onCancel,
}: EditorProps) {
  const tools = useQuery(customAgentToolsQuery()).data
  const [names, setNames] = useState(draft.tools)
  return (
    <EditorFrame
      problem={problem}
      busy={busy}
      onCancel={onCancel}
      onDone={() =>
        onDone(sameKeys(names, draft.tools) ? null : { tools: names })
      }
    >
      <ChipPicker
        label="Tools"
        value={names}
        onChange={setNames}
        choices={(tools ?? []).map((t) => ({ key: t.name, label: t.name }))}
      />
    </EditorFrame>
  )
}

export function TellEditor({
  draft,
  busy,
  problem,
  onDone,
  onCancel,
}: EditorProps) {
  const users = useQuery(usersQuery()).data
  const teams = useQuery(teamsQuery()).data
  const [keys, setKeys] = useState(() => tellOf(draft))
  return (
    <EditorFrame
      problem={problem}
      busy={busy}
      onCancel={onCancel}
      onDone={() =>
        onDone(sameKeys(keys, tellOf(draft)) ? null : tellEdit(keys))
      }
    >
      <ChipPicker
        label="Tell"
        value={keys}
        onChange={setKeys}
        choices={[
          ...(users ?? []).map((u) => ({
            key: pickKey("user", u.id),
            label: u.name,
          })),
          ...(teams ?? []).map((t) => ({
            key: pickKey("team", t.id),
            label: t.name,
          })),
        ]}
      />
    </EditorFrame>
  )
}

export function ModelEditor({
  draft,
  busy,
  problem,
  onDone,
  onCancel,
}: EditorProps) {
  const catalogue = useModelCatalogue().data
  const [model, setModel] = useState(draft.model ?? "")
  const [effort, setEffort] = useState(draft.effort ?? "")
  const models = [
    { value: "", label: serverDefaultModel },
    ...(catalogue?.models ?? []).map((m) => ({ value: m.id, label: m.label })),
  ]
  const efforts = catalogue?.models.find((m) => m.id === model)?.efforts ?? []
  const effortItems = [
    { value: "", label: "Model default" },
    ...efforts.map((e) => ({ value: e, label: e })),
  ]
  return (
    <EditorFrame
      problem={problem}
      busy={busy}
      onCancel={onCancel}
      onDone={() =>
        onDone(
          model === (draft.model ?? "") && effort === (draft.effort ?? "")
            ? null
            : modelEdit(model, effort)
        )
      }
    >
      <div className="flex flex-wrap gap-2">
        <Select
          items={models}
          value={model}
          onValueChange={(next: string | null) => {
            setModel(next ?? "")
            setEffort("")
          }}
        >
          <SelectTrigger aria-label="Model" className="min-w-48 bg-background">
            <SelectValue placeholder={serverDefaultModel} />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            {models.map((m) => (
              <SelectItem key={m.value} value={m.value}>
                {m.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {efforts.length === 0 ? null : (
          <Select
            items={effortItems}
            value={effort}
            onValueChange={(next: string | null) => setEffort(next ?? "")}
          >
            <SelectTrigger
              aria-label="Effort"
              className="min-w-40 bg-background"
            >
              <SelectValue placeholder="Model default" />
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false} align="start">
              {effortItems.map((e) => (
                <SelectItem key={e.value} value={e.value}>
                  {e.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
    </EditorFrame>
  )
}

export function BudgetEditor({
  draft,
  busy,
  problem,
  onDone,
  onCancel,
}: EditorProps) {
  const [perRun, setPerRun] = useState(String(draft.cost_cap_usd ?? ""))
  const [perMonth, setPerMonth] = useState(String(draft.monthly_cap_usd ?? ""))
  const [invalid, setInvalid] = useState<string | null>(null)
  return (
    <EditorFrame
      problem={invalid ?? problem}
      busy={busy}
      onCancel={onCancel}
      onDone={() => {
        const built = budgetEdit(perRun, perMonth)
        if ("problem" in built) {
          setInvalid(built.problem)
          return
        }
        setInvalid(null)
        const { cost_cap_usd, monthly_cap_usd } = built.edit
        onDone(
          cost_cap_usd === draft.cost_cap_usd &&
            monthly_cap_usd === draft.monthly_cap_usd
            ? null
            : built.edit
        )
      }}
    >
      <div className="flex flex-wrap gap-2">
        <UnitInput
          aria-label="Budget per run"
          inputMode="decimal"
          autoComplete="off"
          placeholder="No limit"
          prefix="$"
          suffix="a run"
          groupClassName="w-40 bg-background"
          value={perRun}
          onChange={(event) => setPerRun(event.target.value)}
        />
        <UnitInput
          aria-label="Budget per month"
          inputMode="decimal"
          autoComplete="off"
          placeholder="No limit"
          prefix="$"
          suffix="a month"
          groupClassName="w-44 bg-background"
          value={perMonth}
          onChange={(event) => setPerMonth(event.target.value)}
        />
      </div>
    </EditorFrame>
  )
}
