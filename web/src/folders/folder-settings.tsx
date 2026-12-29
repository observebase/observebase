import { useId, useState, type SubmitEvent } from "react"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { RoleNote } from "@/components/role-note"
import { Button } from "@/components/ui/button"
import { FieldError, invalidProps } from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { cleanText, lineRule, textError } from "@/lib/user-text"

import { DeleteFolderCard } from "./delete-folder-card"
import { FolderAccessCard } from "./folder-access-card"
import { levelLabels } from "./grants"
import { useRenameFolder, type Folder } from "./queries"

const maxTitleLength = 100

export function FolderSettingsBody({ folder }: { folder: Folder }) {
  if (folder.kind === "general" || folder.kind === "personal") return null
  const allowed = folder.allowed_actions
  const canSetPermissions = allowed.includes("set_permissions")
  return (
    <>
      {canSetPermissions ? null : (
        <RoleNote>{`Your access: ${levelLabels[folder.level]}`}</RoleNote>
      )}
      {allowed.includes("rename") ? (
        <NameCard key={folder.id} folder={folder} />
      ) : null}
      <FolderAccessCard folderId={folder.id} readOnly={!canSetPermissions} />
      {allowed.includes("delete") ? <DeleteFolderCard folder={folder} /> : null}
    </>
  )
}

function NameCard({ folder }: { folder: Folder }) {
  const [typed, setTyped] = useState<string | null>(null)
  const draft = typed ?? folder.title
  const headingId = useId()
  const inputId = useId()
  const errorId = useId()
  const rename = useRenameFolder(folder.id)
  const trimmed = cleanText(draft)
  const problem =
    draft === "" ? null : textError("name", draft, lineRule(maxTitleLength))
  const canRename =
    trimmed !== "" &&
    problem === null &&
    trimmed !== folder.title &&
    !rename.isPending

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (!canRename) return
    rename.mutateAsync(trimmed).then(
      () => toast.success("Folder renamed"),
      (error: unknown) => {
        const reason = problemText(error, {
          codes: { folder_exists: "A folder with this name already exists." },
        })
        toast.error(`Could not rename the folder to "${trimmed}". ${reason}`)
      }
    )
  }

  return (
    <section
      aria-labelledby={headingId}
      className="rounded-card border bg-background"
    >
      <div className="border-b px-4 py-3.5">
        <h2 id={headingId} className="text-sm font-semibold">
          Name
        </h2>
      </div>
      <form onSubmit={submit} className="flex flex-col gap-2 px-4 py-3">
        <div className="flex flex-wrap gap-2">
          <label htmlFor={inputId} className="sr-only">
            Folder name
          </label>
          <Input
            id={inputId}
            className="min-w-[240px] flex-1"
            autoComplete="off"
            {...invalidProps(errorId, problem)}
            value={draft}
            onChange={(event) => setTyped(event.target.value)}
          />
          <Button
            type="submit"
            disabled={!canRename}
            aria-busy={rename.isPending}
          >
            {rename.isPending ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="motion-safe:animate-spin"
              />
            ) : null}
            Rename
          </Button>
        </div>
        {problem === null ? null : (
          <FieldError id={errorId}>{problem}</FieldError>
        )}
      </form>
    </section>
  )
}
