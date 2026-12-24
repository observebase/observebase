import {
  useEffect,
  useId,
  useRef,
  useState,
  type SubmitEvent,
  type ReactNode,
} from "react"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Textarea } from "@/components/ui/textarea"
import { moveChoices } from "@/folders/move-targets"
import type { Folder } from "@/folders/queries"
import { cleanText } from "@/lib/user-text"
import type { Dashboard } from "@/spec"

import { useMoveDashboard } from "../queries"
import { quickChangeProblem, useQuickChange } from "../quick-change"
import { saveToast } from "../save-outcome"
import {
  applyDetails,
  changedDetails,
  descriptionError,
  detailsOf,
  detailsSummary,
  parseTags,
  sameDetails,
  titleError,
  type Details,
} from "./details"

type Edits = {
  title?: string
  description?: string
  tags?: string
  folder?: string | undefined
}

type Props = {
  dashboardId: string
  spec: Dashboard
  folder: { id: string; personal: boolean }
  folders: readonly Folder[]
  open: boolean
  onOpenChange: (open: boolean) => void
  finalFocus: () => HTMLElement | boolean
}

export function DetailsDialog({
  dashboardId,
  spec,
  folder,
  folders,
  open,
  onOpenChange,
  finalFocus,
}: Props) {
  const save = useQuickChange(dashboardId)
  const move = useMoveDashboard(dashboardId)
  const ids = useId()
  const titleId = `${ids}-title`
  const descriptionId = `${ids}-description`
  const tagsId = `${ids}-tags`
  const folderId = `${ids}-folder`
  const titleRef = useRef<HTMLInputElement>(null)
  const mounted = useRef(false)
  const [edits, setEdits] = useState<Edits>({})
  const [submitted, setSubmitted] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const pending = save.isPending

  const current = detailsOf(spec)
  const title = edits.title ?? current.title
  const description = edits.description ?? current.description
  const tagsText = edits.tags ?? current.tags.join(", ")
  const titleProblem = titleError(title)
  const descriptionProblem = descriptionError(description)
  const parsedTags = parseTags(tagsText)
  const tagsProblem = "error" in parsedTags ? parsedTags.error : null
  const next: Details | null =
    titleProblem === null && descriptionProblem === null && !tagsProblem
      ? {
          title: cleanText(title),
          description: description.trim(),
          tags: "tags" in parsedTags ? parsedTags.tags : [],
        }
      : null
  const folderItems = moveChoices(folders, folder.id).map((choice) => ({
    value: choice.id,
    label: choice.title,
  }))
  const folderChoice = edits.folder ?? folder.id
  const folderChanged = folderChoice !== folder.id
  const detailsChanged = next !== null && !sameDetails(current, next)
  const unchanged = next !== null && !detailsChanged && !folderChanged
  const shown = (field: keyof Edits, message: string | null) =>
    message !== null && (submitted || edits[field] !== undefined)
      ? message
      : null

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  function close() {
    onOpenChange(false)
    setEdits({})
    setSubmitted(false)
    setProblem(null)
  }

  function changeOpen(value: boolean) {
    if (value || pending) onOpenChange(value)
    else close()
  }

  function moveToChosen() {
    const target = folderItems.find((item) => item.value === folderChoice)
    const verb = folder.personal ? "Published" : "Moved"
    close()
    move.mutateAsync({ id: dashboardId, folderId: folderChoice }).then(
      () => toast.success(`${verb} to ${target?.label ?? "the folder"}`),
      (failure: unknown) =>
        toast.error(`Could not move the dashboard. ${loadProblemText(failure)}`)
    )
  }

  function saveDetails(details: Details) {
    const changes = changedDetails(current, details)
    const failed =
      changes.title === undefined
        ? "Could not save the details."
        : `Could not rename the dashboard to "${changes.title}".`
    onOpenChange(false)
    save
      .mutateAsync({
        summary: detailsSummary(current, details),
        show: (saved) =>
          applyDetails(saved, { ...detailsOf(saved), ...changes }),
      })
      .then(
        (outcome) => {
          toast.success(saveToast(outcome))
          if (folderChanged) moveToChosen()
          else close()
        },
        (failure: unknown) => {
          const message = quickChangeProblem(failure, failed)
          setProblem(message)
          toast.error(
            message,
            mounted.current
              ? {
                  action: {
                    label: "Edit again",
                    onClick: () => onOpenChange(true),
                  },
                }
              : undefined
          )
        }
      )
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    setSubmitted(true)
    if (next === null || unchanged || pending) return
    setProblem(null)
    if (detailsChanged) saveDetails(next)
    else moveToChosen()
  }

  const spinner = pending ? (
    <LoaderCircleIcon
      aria-hidden="true"
      className="size-3.5 motion-safe:animate-spin"
    />
  ) : null

  return (
    <Dialog open={open} onOpenChange={changeOpen}>
      <DialogContent
        className="sm:max-w-md"
        initialFocus={titleRef}
        finalFocus={finalFocus}
      >
        <form className="grid gap-4" onSubmit={submit} noValidate>
          <DialogHeader>
            <DialogTitle>Edit details</DialogTitle>
          </DialogHeader>
          <Field
            id={titleId}
            label="Title"
            error={shown("title", titleProblem)}
          >
            <Input
              id={titleId}
              ref={titleRef}
              autoComplete="off"
              value={title}
              readOnly={pending}
              aria-invalid={shown("title", titleProblem) !== null}
              aria-describedby={
                shown("title", titleProblem) !== null
                  ? `${titleId}-error`
                  : undefined
              }
              onChange={(event) =>
                setEdits({ ...edits, title: event.target.value })
              }
            />
          </Field>
          <Field
            id={descriptionId}
            label="Description"
            error={shown("description", descriptionProblem)}
          >
            <Textarea
              id={descriptionId}
              rows={4}
              value={description}
              readOnly={pending}
              aria-invalid={shown("description", descriptionProblem) !== null}
              aria-describedby={
                shown("description", descriptionProblem) !== null
                  ? `${descriptionId}-error`
                  : undefined
              }
              onChange={(event) =>
                setEdits({ ...edits, description: event.target.value })
              }
            />
          </Field>
          <Field id={tagsId} label="Tags" error={shown("tags", tagsProblem)}>
            <Input
              id={tagsId}
              autoComplete="off"
              value={tagsText}
              readOnly={pending}
              aria-invalid={shown("tags", tagsProblem) !== null}
              aria-describedby={
                shown("tags", tagsProblem) !== null
                  ? `${tagsId}-error`
                  : undefined
              }
              onChange={(event) =>
                setEdits({ ...edits, tags: event.target.value })
              }
            />
          </Field>
          <Field id={folderId} label="Folder" error={null}>
            <Select
              items={folderItems}
              value={folderChoice}
              disabled={pending || folderItems.length < 2}
              onValueChange={(value) =>
                setEdits({ ...edits, folder: value ?? undefined })
              }
            >
              <SelectTrigger id={folderId} className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="start">
                {folderItems.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          {problem === null ? null : (
            <Alert variant="destructive">
              <AlertDescription>{problem}</AlertDescription>
            </Alert>
          )}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => changeOpen(false)}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              focusableWhenDisabled
              disabled={pending || unchanged}
              aria-busy={pending}
            >
              {spinner}
              {pending ? "Saving" : problem === null ? "Save" : "Try again"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function Field({
  id,
  label,
  error,
  children,
}: {
  id: string
  label: string
  error: string | null
  children: ReactNode
}) {
  return (
    <div className="grid gap-2">
      <Label htmlFor={id}>{label}</Label>
      {children}
      {error !== null ? (
        <p id={`${id}-error`} role="alert" className="text-sm text-destructive">
          {error}
        </p>
      ) : null}
    </div>
  )
}
