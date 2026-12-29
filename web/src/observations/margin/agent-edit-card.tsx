import { useRouteContext } from "@tanstack/react-router"
import { Trash2Icon, Undo2Icon, XIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { RunLink } from "@/conversation/run-answer"

import type { Block } from "../queries"
import {
  closeAgentEdit,
  undoProblem,
  useUndoAgentEdit,
  type AgentEdit,
} from "./agent-edits"
import { useMarginHost } from "./margin-context"
import { NoteByline } from "./note-byline"

function askerName(
  askedBy: AgentEdit["askedBy"],
  readerId: string
): string | null {
  if (askedBy === null) return null
  return askedBy.id === readerId ? "you" : askedBy.name
}

export function AgentEditCard({
  edit,
  block,
}: {
  edit: AgentEdit
  block: Block
}) {
  const { mayChangePage, beforeWrite, onReturn } = useMarginHost()
  const { principal } = useRouteContext({ from: "/_authed" })
  const undo = useUndoAgentEdit(block.observation_id)
  const { version, before, askedBy } = edit
  const runId = version.author.run_id ?? ""
  const asker = askerName(askedBy, principal.id)
  const isNew = before.kind === "nothing"
  const mayUndo =
    mayChangePage &&
    before.kind !== "unknown" &&
    block.allowed_actions.includes(isNew ? "remove" : "update")

  async function undoIt() {
    if (undo.isPending) return
    await beforeWrite()
    undo.mutate(edit, {
      onSuccess: () => {
        if (!isNew) onReturn(block.id)
      },
      onError: (error) => toast.error(undoProblem(error)),
    })
  }

  return (
    <div className="flex flex-col gap-2 pr-6">
      <NoteByline actor={version.author} at={version.created_at}>
        <span className="block wrap-anywhere text-muted-foreground">
          {isNew ? "added this block" : "edited this block"}
          {asker === null ? null : `, asked by ${asker}`}
        </span>
      </NoteByline>
      <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        {mayUndo ? (
          <Button
            variant="outline"
            size="sm"
            className="text-foreground"
            aria-disabled={undo.isPending || undefined}
            aria-busy={undo.isPending || undefined}
            onClick={() => void undoIt()}
          >
            {isNew ? (
              <Trash2Icon aria-hidden="true" />
            ) : (
              <Undo2Icon aria-hidden="true" />
            )}
            {isNew ? "Remove" : "Undo"}
          </Button>
        ) : null}
        {runId === "" ? null : <RunLink runId={runId} />}
      </div>
      <Button
        size="icon-xs"
        className="absolute top-2 right-2"
        aria-label="Close this note"
        title="Close this note"
        onClick={() => {
          closeAgentEdit(edit)
          onReturn(block.id)
        }}
      >
        <XIcon aria-hidden="true" />
      </Button>
    </div>
  )
}
