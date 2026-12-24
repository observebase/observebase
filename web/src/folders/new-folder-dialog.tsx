import { useId, useState, type SubmitEvent, type RefObject } from "react"
import { LoaderCircleIcon } from "lucide-react"

import { problemText } from "@/api/errors"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { FieldError, invalidProps } from "@/components/ui/field-error"
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { cleanText, lineRule, textError } from "@/lib/user-text"

import { useCreateFolder, type Folder } from "./queries"

const maxTitleLength = 100

type Props = {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated: (folder: Folder) => void
  finalFocus?: RefObject<HTMLElement | null>
}

export function NewFolderDialog({
  open,
  onOpenChange,
  onCreated,
  finalFocus,
}: Props) {
  const inputId = useId()
  const create = useCreateFolder()
  const [title, setTitle] = useState("")
  const [problem, setProblem] = useState<string | null>(null)
  const [submitted, setSubmitted] = useState(false)
  const trimmed = cleanText(title)
  const inline =
    trimmed === ""
      ? submitted
        ? "Enter a folder name."
        : null
      : textError("name", title, lineRule(maxTitleLength))
  const errorId = `${inputId}-error`

  function close() {
    onOpenChange(false)
    setTitle("")
    setProblem(null)
    setSubmitted(false)
    create.reset()
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    setSubmitted(true)
    if (trimmed === "" || inline !== null || create.isPending) return
    setProblem(null)
    create.mutate(trimmed, {
      onSuccess: (folder) => {
        close()
        onCreated(folder)
      },
      onError: (error) =>
        setProblem(
          problemText(error, {
            codes: {
              folder_exists: "A folder with this name already exists.",
            },
          })
        ),
    })
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) onOpenChange(true)
        else if (!create.isPending) close()
      }}
    >
      <DialogContent finalFocus={finalFocus}>
        <form onSubmit={submit} className="grid gap-4" noValidate>
          <DialogHeader>
            <DialogTitle>New folder</DialogTitle>
          </DialogHeader>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={inputId}>Name</Label>
            <Input
              id={inputId}
              autoComplete="off"
              value={title}
              {...invalidProps(errorId, inline)}
              onChange={(event) => {
                setTitle(event.target.value)
                setProblem(null)
              }}
            />
            {inline === null ? null : (
              <FieldError id={errorId}>{inline}</FieldError>
            )}
          </div>
          {problem === null ? null : (
            <Alert variant="destructive">
              <AlertDescription>{problem}</AlertDescription>
            </Alert>
          )}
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
              {create.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              Create folder
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
