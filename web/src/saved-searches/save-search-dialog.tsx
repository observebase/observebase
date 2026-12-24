import { useId, useRef, useState, type SubmitEvent } from "react"
import { useQuery } from "@tanstack/react-query"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { foldersQuery } from "@/folders/queries"

import { defaultTitle, saveTargets, type SearchDraft } from "./draft"
import { useSaveSearch, type SavedSearch } from "./queries"

const maxTitleLength = 120

type Props = {
  draft: SearchDraft
  open: boolean
  onOpenChange: (open: boolean) => void
  finalFocus: () => HTMLElement | boolean
  suggestedTitle?: string
  onSaved?: (saved: SavedSearch) => void
}

const unnamedText = "Name the search."

export function SaveSearchDialog({
  draft,
  open,
  onOpenChange,
  finalFocus,
  suggestedTitle,
  onSaved,
}: Props) {
  const ids = useId()
  const titleRef = useRef<HTMLInputElement>(null)
  const folders = useQuery(foldersQuery())
  const save = useSaveSearch()
  const [titleEdit, setTitleEdit] = useState<string>()
  const [folderEdit, setFolderEdit] = useState<string>()
  const [problem, setProblem] = useState<string | null>(null)

  const targets = saveTargets(folders.data ?? [])
  const title = titleEdit ?? suggestedTitle ?? defaultTitle(draft)
  const titleProblem =
    titleEdit !== undefined && title.trim() === "" ? unnamedText : null
  const folder = folderEdit ?? targets.initial
  const items = targets.choices.map((choice) => ({
    value: choice.id,
    label: choice.title,
  }))

  function close() {
    onOpenChange(false)
    setTitleEdit(undefined)
    setFolderEdit(undefined)
    setProblem(null)
    save.reset()
  }

  function changeOpen(next: boolean) {
    if (next) onOpenChange(true)
    else if (!save.isPending) close()
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (title.trim() === "" || folder === null || save.isPending) return
    setProblem(null)
    const folderTitle = items.find((item) => item.value === folder)?.label
    save.mutate(
      { ...draft, title: title.trim(), folder_id: folder },
      {
        onSuccess: (saved) => {
          toast.success(`Saved "${saved.title}" in ${folderTitle}`)
          onSaved?.(saved)
          close()
        },
        onError: (error) => setProblem(loadProblemText(error)),
      }
    )
  }

  return (
    <Dialog open={open} onOpenChange={changeOpen}>
      <DialogContent
        className="sm:max-w-md"
        initialFocus={titleRef}
        finalFocus={finalFocus}
      >
        <form className="grid gap-4" onSubmit={submit} noValidate>
          <DialogHeader>
            <DialogTitle>Save search</DialogTitle>
          </DialogHeader>
          <div className="grid gap-2">
            <Label htmlFor={`${ids}-title`}>Title</Label>
            <Input
              id={`${ids}-title`}
              ref={titleRef}
              autoComplete="off"
              maxLength={maxTitleLength}
              value={title}
              readOnly={save.isPending}
              onFocus={(event) => {
                if (titleEdit === undefined) event.currentTarget.select()
              }}
              onChange={(event) => setTitleEdit(event.target.value)}
              {...invalidProps(`${ids}-title-problem`, titleProblem)}
            />
            {titleProblem === null ? null : (
              <FieldError id={`${ids}-title-problem`}>
                {titleProblem}
              </FieldError>
            )}
          </div>
          <div className="grid gap-2">
            <Label htmlFor={`${ids}-folder`}>Folder</Label>
            <Select
              items={items}
              value={folder}
              disabled={save.isPending}
              onValueChange={(next) => setFolderEdit(next ?? undefined)}
            >
              <SelectTrigger id={`${ids}-folder`} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="start">
                {items.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {problem !== null ? (
            <Alert variant="destructive">
              <AlertDescription>{problem}</AlertDescription>
            </Alert>
          ) : null}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              aria-disabled={save.isPending}
              onClick={() => changeOpen(false)}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              focusableWhenDisabled
              disabled={
                save.isPending || title.trim() === "" || folder === null
              }
              aria-busy={save.isPending}
            >
              {save.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              Save
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
