import { useId, useRef, useState, type SubmitEvent } from "react"
import { LoaderCircleIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"

import {
  useCreateWorkspace,
  useDeleteWorkspace,
  useUpdateWorkspace,
  useWorkspaceChanging,
  workspaceProblems,
  type Workspace,
} from "./manage-queries"
import { nameProblem, slugProblem, suggestSlug } from "./slug"

export type WorkspaceChange = "rename" | "suspend" | "delete"

export type PendingChange = {
  kind: WorkspaceChange
  workspace: Workspace
  trigger: HTMLElement | null
}

function Busy({ pending }: { pending: boolean }) {
  return pending ? (
    <LoaderCircleIcon aria-hidden="true" className="motion-safe:animate-spin" />
  ) : null
}

function Problem({ text }: { text: string | null }) {
  return text === null ? null : (
    <Alert variant="destructive">
      <AlertDescription>{text}</AlertDescription>
    </Alert>
  )
}

export function CreateWorkspaceButton() {
  const trigger = useRef<HTMLButtonElement>(null)
  const nameId = useId()
  const slugId = useId()
  const slugHintId = useId()
  const create = useCreateWorkspace()
  const [open, setOpen] = useState(false)
  const [name, setName] = useState("")
  const [slug, setSlug] = useState<string | null>(null)
  const [problem, setProblem] = useState<string | null>(null)
  const shownSlug = slug ?? suggestSlug(name)
  const slugCheck = shownSlug === "" ? null : slugProblem(shownSlug)

  function close() {
    setOpen(false)
    setName("")
    setSlug(null)
    setProblem(null)
    create.reset()
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (create.isPending) return
    const found = nameProblem(name) ?? slugProblem(shownSlug)
    setProblem(found)
    if (found !== null) return
    create.mutate(
      { name: name.trim(), slug: shownSlug },
      {
        onSuccess: (workspace) => {
          toast.success(`Created ${workspace.name}`)
          close()
        },
        onError: (error) => setProblem(problemText(error, workspaceProblems)),
      }
    )
  }

  return (
    <>
      <Button ref={trigger} onClick={() => setOpen(true)}>
        <PlusIcon aria-hidden="true" />
        Create workspace
      </Button>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (next) setOpen(true)
          else if (!create.isPending) close()
        }}
      >
        <DialogContent finalFocus={trigger}>
          <form noValidate onSubmit={submit} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>Create workspace</DialogTitle>
            </DialogHeader>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={nameId}>Name</Label>
              <Input
                id={nameId}
                autoComplete="off"
                className="narrow:h-11"
                value={name}
                onChange={(event) => {
                  setName(event.target.value)
                  setProblem(null)
                }}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={slugId}>Address</Label>
              <div className="flex items-center gap-1">
                <span aria-hidden="true" className="text-muted-foreground">
                  /w/
                </span>
                <Input
                  id={slugId}
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono narrow:h-11"
                  value={shownSlug}
                  aria-describedby={slugCheck === null ? undefined : slugHintId}
                  aria-invalid={slugCheck !== null}
                  onChange={(event) => {
                    setSlug(event.target.value)
                    setProblem(null)
                  }}
                />
              </div>
              {slugCheck === null ? null : (
                <span id={slugHintId} className="text-xs text-muted-foreground">
                  {slugCheck}
                </span>
              )}
            </div>
            <Problem text={problem} />
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={create.isPending}
                onClick={close}
              >
                Cancel
              </Button>
              <Button type="submit" aria-busy={create.isPending}>
                <Busy pending={create.isPending} />
                Create workspace
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  )
}

function RenameForm({
  workspace,
  onDone,
}: {
  workspace: Workspace
  onDone: () => void
}) {
  const nameId = useId()
  const update = useUpdateWorkspace()
  const [name, setName] = useState(workspace.name)
  const [problem, setProblem] = useState<string | null>(null)

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (update.isPending) return
    const found = nameProblem(name)
    setProblem(found)
    if (found !== null) return
    update.mutate(
      { id: workspace.id, name: name.trim() },
      {
        onSuccess: (renamed) => {
          toast.success(`Renamed to ${renamed.name}`)
          onDone()
        },
        onError: (error) => setProblem(problemText(error, workspaceProblems)),
      }
    )
  }

  return (
    <form noValidate onSubmit={submit} className="grid gap-4">
      <DialogHeader>
        <DialogTitle>Rename {workspace.name}</DialogTitle>
      </DialogHeader>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={nameId}>Name</Label>
        <Input
          id={nameId}
          autoComplete="off"
          className="narrow:h-11"
          value={name}
          onChange={(event) => {
            setName(event.target.value)
            setProblem(null)
          }}
        />
      </div>
      <Problem text={problem} />
      <DialogFooter>
        <Button
          type="button"
          variant="outline"
          disabled={update.isPending}
          onClick={onDone}
        >
          Cancel
        </Button>
        <Button type="submit" aria-busy={update.isPending}>
          <Busy pending={update.isPending} />
          Rename
        </Button>
      </DialogFooter>
    </form>
  )
}

function SuspendForm({
  workspace,
  onDone,
}: {
  workspace: Workspace
  onDone: () => void
}) {
  const update = useUpdateWorkspace()
  const [problem, setProblem] = useState<string | null>(null)

  function suspend() {
    update.mutate(
      { id: workspace.id, state: "suspended" },
      {
        onSuccess: () => {
          toast.success(`Suspended ${workspace.name}`)
          onDone()
        },
        onError: (error) => setProblem(problemText(error, workspaceProblems)),
      }
    )
  }

  return (
    <div className="grid gap-4">
      <DialogHeader>
        <DialogTitle>Suspend {workspace.name}?</DialogTitle>
      </DialogHeader>
      <Problem text={problem} />
      <DialogFooter>
        <Button
          type="button"
          variant="outline"
          disabled={update.isPending}
          onClick={onDone}
        >
          Cancel
        </Button>
        <Button
          type="button"
          variant="destructive"
          aria-busy={update.isPending}
          onClick={() => {
            if (!update.isPending) suspend()
          }}
        >
          <Busy pending={update.isPending} />
          Suspend workspace
        </Button>
      </DialogFooter>
    </div>
  )
}

function DeleteForm({
  workspace,
  onDone,
}: {
  workspace: Workspace
  onDone: () => void
}) {
  const confirmId = useId()
  const remove = useDeleteWorkspace()
  const [typed, setTyped] = useState("")
  const [problem, setProblem] = useState<string | null>(null)
  const ready = typed === workspace.slug

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (!ready || remove.isPending) return
    remove.mutate(workspace.id, {
      onSuccess: () => {
        toast.success(`Deleting ${workspace.name}`)
        onDone()
      },
      onError: (error) => setProblem(problemText(error, workspaceProblems)),
    })
  }

  return (
    <form noValidate onSubmit={submit} className="grid gap-4">
      <DialogHeader>
        <DialogTitle>Delete {workspace.name}?</DialogTitle>
      </DialogHeader>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={confirmId}>
          <span>
            Type <b className="font-mono">{workspace.slug}</b> to confirm
          </span>
        </Label>
        <Input
          id={confirmId}
          autoComplete="off"
          spellCheck={false}
          className="font-mono narrow:h-11"
          value={typed}
          onChange={(event) => {
            setTyped(event.target.value)
            setProblem(null)
          }}
        />
      </div>
      <Problem text={problem} />
      <DialogFooter>
        <Button
          type="button"
          variant="outline"
          disabled={remove.isPending}
          onClick={onDone}
        >
          Cancel
        </Button>
        <Button
          type="submit"
          variant="destructive"
          disabled={!ready}
          aria-busy={remove.isPending}
        >
          <Busy pending={remove.isPending} />
          Delete workspace
        </Button>
      </DialogFooter>
    </form>
  )
}

export function WorkspaceChangeDialog({
  change,
  onClose,
}: {
  change: PendingChange | null
  onClose: () => void
}) {
  const forms = {
    rename: RenameForm,
    suspend: SuspendForm,
    delete: DeleteForm,
  }
  const changing = useWorkspaceChanging()
  const Form = change === null ? null : forms[change.kind]
  return (
    <Dialog
      open={change !== null}
      onOpenChange={(next) => {
        if (!next && !changing) onClose()
      }}
    >
      <DialogContent finalFocus={() => change?.trigger ?? true}>
        {Form === null || change === null ? null : (
          <Form
            key={`${change.kind}:${change.workspace.id}`}
            workspace={change.workspace}
            onDone={onClose}
          />
        )}
      </DialogContent>
    </Dialog>
  )
}
