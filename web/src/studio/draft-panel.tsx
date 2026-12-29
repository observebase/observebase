import { useId, useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { LoaderCircleIcon } from "lucide-react"

import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { DockHeader } from "@/components/dock/dock-header"
import { DockPanel } from "@/components/dock/dock-panel"
import { Label } from "@/components/ui/label"
import { foldersQuery } from "@/folders/queries"
import { FolderSelect } from "@/observations/folder-select"
import { SidePanel } from "@/shell/side-panel"
import { useNarrow } from "@/lib/use-narrow"

import { draftStatus } from "./draft-edit"
import { DraftRows, type EditControls, type EditTarget } from "./draft-rows"
import { WakesOn } from "./draft-wakes"
import type { EditCustomAgentDraft, CustomAgentDraft } from "./queries"
import { Muted } from "./section"

type Props = {
  draft: CustomAgentDraft | null
  drafting: boolean
  saving: boolean
  problem: string | null
  onSave: () => void
  onDiscard: () => void
  onEdit?: (edit: EditCustomAgentDraft) => Promise<string | null>
  inline?: boolean
  observationFolderId: string | null
  onObservationFolderChange: (folderId: string | null) => void
}

type EditHandler = NonNullable<Props["onEdit"]>

export function useEditControls(
  onEdit: EditHandler,
  number: number | undefined,
  locked: boolean,
  initial?: EditTarget
): EditControls
export function useEditControls(
  onEdit: EditHandler | undefined,
  number: number | undefined,
  locked: boolean,
  initial?: EditTarget
): EditControls | undefined
export function useEditControls(
  onEdit: EditHandler | undefined,
  number: number | undefined,
  locked: boolean,
  initial?: EditTarget
): EditControls | undefined {
  const [open, setOpen] = useState<{
    target: EditTarget
    number: number | undefined
  } | null>(initial === undefined ? null : { target: initial, number })
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  if (onEdit === undefined) return undefined
  const active = open !== null && open.number === number ? open.target : null
  return {
    active,
    frozen: busy || locked,
    problem,
    open: (target) => {
      setProblem(null)
      setOpen({ target, number })
    },
    cancel: () => {
      setProblem(null)
      setOpen(null)
    },
    commit: (patch) => {
      if (patch === null) {
        setOpen(null)
        return
      }
      setBusy(true)
      setProblem(null)
      void onEdit(patch).then((failed) => {
        setBusy(false)
        if (failed === null) setOpen(null)
        else setProblem(failed)
      })
    },
  }
}

function ObservationFolderField({
  folderId,
  disabled,
  onChange,
}: {
  folderId: string | null
  disabled: boolean
  onChange: (folderId: string | null) => void
}) {
  const id = useId()
  const folders = useQuery(foldersQuery()).data
  const folder = folders?.find((f) => f.id === folderId)
  const shared = folder !== undefined && !folder.own
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>Folder for its observation</Label>
      <FolderSelect
        id={id}
        value={folderId}
        disabled={disabled}
        onChange={onChange}
        describedBy={`${id}-hint`}
      />
      <p id={`${id}-hint`} className="text-xs text-muted-foreground">
        {shared
          ? `Everyone who can open ${folder.title} can read what the agent finds.`
          : "The agent keeps what it finds in an observation. Choose a shared folder so that your team can read it."}
      </p>
    </div>
  )
}

function useDraftParts({
  draft,
  drafting,
  saving,
  problem,
  onSave,
  onDiscard,
  onEdit,
  observationFolderId,
  onObservationFolderChange,
}: Props) {
  const folders = useQuery(foldersQuery()).data
  const edit = useEditControls(onEdit, draft?.number, drafting || saving)
  const folderTitle = (id: string) =>
    folders?.find((f) => f.id === id)?.title ?? id

  const busy = saving || drafting || (edit?.frozen ?? false)
  const title = draft?.name ?? "New agent"
  const description = draft === null ? undefined : draftStatus(draft)
  const controls = (
    <>
      {draft === null ? null : (
        <Button variant="ghost" disabled={busy} onClick={onDiscard}>
          Discard
        </Button>
      )}
      <Button
        disabled={draft === null || busy}
        aria-busy={saving}
        onClick={onSave}
      >
        {saving ? (
          <LoaderCircleIcon
            aria-hidden="true"
            className="motion-safe:animate-spin"
          />
        ) : null}
        Save agent
      </Button>
    </>
  )
  const content = (
    <>
      {problem === null ? null : (
        <Alert variant="destructive">
          <AlertDescription>{problem}</AlertDescription>
        </Alert>
      )}
      <div className="flex flex-col">
        <DraftRows draft={draft} edit={edit} />
        <WakesOn draft={draft} folderTitle={folderTitle} edit={edit} />
      </div>
      {draft === null ? null : (
        <ObservationFolderField
          folderId={observationFolderId}
          disabled={busy}
          onChange={onObservationFolderChange}
        />
      )}
      {draft === null || draft.left_out.length === 0 ? null : (
        <Muted>Left out: {draft.left_out.join(", ")}</Muted>
      )}
    </>
  )
  return { title, description, controls, content }
}

function DraftCard(props: Props) {
  const titleId = useId()
  const { title, description, controls, content } = useDraftParts(props)
  return (
    <section
      aria-labelledby={titleId}
      className="flex flex-col gap-4 rounded-card border p-4"
    >
      <header className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h2 id={titleId} className="text-[15px] font-semibold wrap-anywhere">
            {title}
          </h2>
          {description === undefined ? null : (
            <p className="text-13 text-muted-foreground">{description}</p>
          )}
        </div>
        <div className="flex items-center gap-1.5">{controls}</div>
      </header>
      {content}
    </section>
  )
}

export function DraftDock(props: Props) {
  const titleId = useId()
  const heading = useRef<HTMLHeadingElement>(null)
  const { title, description, controls, content } = useDraftParts(props)
  return (
    <DockPanel
      panelKey="agent-draft"
      labelledBy={titleId}
      size={{ kind: "agent-draft", name: "draft", initial: 600 }}
      stacked="container"
    >
      <DockHeader
        headingId={titleId}
        headingRef={heading}
        title={title}
        description={description}
        controls={controls}
        closeLabel="Close"
      />
      <div className="relative flex min-h-0 flex-1 flex-col gap-4 overflow-auto p-4">
        {content}
      </div>
    </DockPanel>
  )
}

function HostedPanel(props: Props) {
  const { title, description, controls, content } = useDraftParts(props)
  return (
    <SidePanel
      title={title}
      panelKey="agent-draft"
      kind="agent-draft"
      initialWidth={600}
      takesFocus={false}
      description={description}
      controls={controls}
    >
      {content}
    </SidePanel>
  )
}

export function DraftPanel(props: Props) {
  const narrow = useNarrow()
  return narrow || props.inline === true ? (
    <DraftCard {...props} />
  ) : (
    <HostedPanel {...props} />
  )
}
