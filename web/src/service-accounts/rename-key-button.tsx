import { useId, useRef, useState, type SubmitEvent } from "react"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import {
  FieldError,
  focusFirstInvalid,
  invalidProps,
} from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"

import { keyNameError } from "./key-status"
import {
  useRenameKey,
  type ServiceAccount,
  type ServiceAccountKey,
} from "./queries"

const renameProblems = {
  codes: { key_revoked: "This key was revoked, so it keeps its name." },
  notFound: "This key no longer exists.",
}

type Props = {
  account: ServiceAccount
  serviceKey: ServiceAccountKey
}

export function RenameKeyButton({ account, serviceKey }: Props) {
  const trigger = useRef<HTMLButtonElement>(null)
  const inputId = useId()
  const problemId = useId()
  const rename = useRenameKey(account.id)
  const [open, setOpen] = useState(false)
  const [edit, setEdit] = useState<string>()
  const [problem, setProblem] = useState<string | null>(null)
  const name = edit ?? serviceKey.name

  function close() {
    setOpen(false)
    setEdit(undefined)
    setProblem(null)
    rename.reset()
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (rename.isPending) return
    const found = keyNameError(name)
    setProblem(found)
    if (found !== null) {
      focusFirstInvalid(event.currentTarget)
      return
    }
    const trimmed = name.trim()
    if (trimmed === serviceKey.name) {
      close()
      return
    }
    rename.mutate(
      { keyId: serviceKey.id, name: trimmed },
      {
        onSuccess: (renamed) => {
          toast.success(`Renamed key to ${renamed.name}`)
          close()
        },
        onError: (error) => setProblem(problemText(error, renameProblems)),
      }
    )
  }

  return (
    <>
      <Button
        ref={trigger}
        variant="outline"
        size="sm"
        className="px-3 font-normal"
        aria-label={`Rename key ${serviceKey.name} for ${account.name}`}
        onClick={() => setOpen(true)}
      >
        Rename
      </Button>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!next && !rename.isPending) close()
        }}
      >
        <DialogContent finalFocus={trigger}>
          <form noValidate onSubmit={submit} className="grid gap-4">
            <DialogHeader>
              <DialogTitle className="wrap-anywhere">
                Rename key {serviceKey.name}
              </DialogTitle>
            </DialogHeader>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={inputId}>Name</Label>
              <Input
                id={inputId}
                autoComplete="off"
                maxLength={64}
                value={name}
                {...invalidProps(problemId, problem)}
                onChange={(event) => {
                  setEdit(event.target.value)
                  setProblem(null)
                }}
              />
              <div className="min-h-4">
                {problem === null ? null : (
                  <FieldError id={problemId}>{problem}</FieldError>
                )}
              </div>
            </div>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={rename.isPending}
                onClick={close}
              >
                Cancel
              </Button>
              <Button type="submit" aria-busy={rename.isPending}>
                {rename.isPending ? (
                  <LoaderCircleIcon
                    aria-hidden="true"
                    className="motion-safe:animate-spin"
                  />
                ) : null}
                Rename key
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  )
}
