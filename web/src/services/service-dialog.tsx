import {
  useId,
  useRef,
  useState,
  type RefObject,
  type SubmitEvent,
} from "react"
import { PlusIcon, XIcon } from "lucide-react"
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

import { OwnerPicker } from "./owner-picker"
import {
  serviceProblems,
  useCreateService,
  useUpdateService,
  type Service,
  type ServiceDetail,
} from "./queries"

const maxNameLength = 200
const maxLinks = 20
const maxLinkTitleLength = 80

type LinkDraft = { key: number; title: string; url: string }

type Props = {
  service?: Service
  onClose: () => void
  onSaved: (saved: ServiceDetail) => void
  finalFocus: RefObject<HTMLElement | null>
}

function filledLinks(drafts: readonly LinkDraft[]): Service["links"] {
  return drafts
    .map(({ title, url }) => ({ title: title.trim(), url: url.trim() }))
    .filter(({ title, url }) => title !== "" || url !== "")
}

function sameLinks(left: Service["links"], right: Service["links"]): boolean {
  return (
    left.length === right.length &&
    left.every(
      ({ title, url }, index) =>
        title === right[index]?.title && url === right[index].url
    )
  )
}

export function ServiceDialog({
  service,
  onClose,
  onSaved,
  finalFocus,
}: Props) {
  const ids = useId()
  const nextKey = useRef(service?.links.length ?? 0)
  const create = useCreateService()
  const update = useUpdateService(service?.id ?? "")
  const pending = create.isPending || update.isPending
  const [opened] = useState(service)
  const [name, setName] = useState("")
  const [owner, setOwner] = useState(service?.owner ?? null)
  const [links, setLinks] = useState<LinkDraft[]>(
    () => service?.links.map((link, key) => ({ key, ...link })) ?? []
  )
  const [problem, setProblem] = useState<string | null>(null)

  function changeLink(key: number, change: Partial<LinkDraft>) {
    setLinks((current) =>
      current.map((link) => (link.key === key ? { ...link, ...change } : link))
    )
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (pending || (service === undefined && name.trim() === "")) return
    setProblem(null)
    const body = {
      owner: owner === null ? null : { kind: owner.kind, id: owner.id },
      links: filledLinks(links),
    }
    const change = {
      ...(owner?.id === opened?.owner?.id ? {} : { owner: body.owner }),
      ...(sameLinks(body.links, opened?.links ?? [])
        ? {}
        : { links: body.links }),
    }
    if (service !== undefined && Object.keys(change).length === 0) {
      onClose()
      return
    }
    const saving =
      service === undefined
        ? create.mutateAsync({ name: name.trim(), ...body })
        : update.mutateAsync(change)
    saving.then(
      (saved) => {
        toast.success(
          service === undefined ? `Added ${saved.name}` : `Saved ${saved.name}`
        )
        onClose()
        onSaved(saved)
      },
      (error: unknown) => setProblem(problemText(error, serviceProblems))
    )
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open && !pending) onClose()
      }}
    >
      <DialogContent
        className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg"
        finalFocus={finalFocus}
      >
        <form className="grid min-w-0 gap-4" onSubmit={submit} noValidate>
          <DialogHeader>
            <DialogTitle className="wrap-anywhere">
              {service === undefined ? "Add service" : `Edit ${service.name}`}
            </DialogTitle>
          </DialogHeader>
          {service === undefined ? (
            <div className="grid gap-2">
              <Label htmlFor={`${ids}-name`}>Name</Label>
              <Input
                id={`${ids}-name`}
                autoComplete="off"
                maxLength={maxNameLength}
                value={name}
                readOnly={pending}
                aria-describedby={`${ids}-name-hint`}
                onChange={(event) => setName(event.target.value)}
              />
              <p
                id={`${ids}-name-hint`}
                className="text-xs text-muted-foreground"
              >
                Use the name your telemetry uses. It cannot be changed later.
              </p>
            </div>
          ) : null}
          <div className="grid gap-2">
            <Label htmlFor={`${ids}-owner`}>Owner</Label>
            <OwnerPicker
              id={`${ids}-owner`}
              value={owner}
              onChange={setOwner}
              disabled={pending}
            />
          </div>
          <fieldset className="grid min-w-0 gap-2">
            <legend className="mb-2 text-sm font-medium">Links</legend>
            {links.map((link, index) => {
              const position = String(index + 1)
              return (
                <div
                  key={link.key}
                  className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)_auto] items-center gap-2"
                >
                  <Input
                    aria-label={`Title of link ${position}`}
                    placeholder="Runbook"
                    maxLength={maxLinkTitleLength}
                    value={link.title}
                    readOnly={pending}
                    onChange={(event) =>
                      changeLink(link.key, { title: event.target.value })
                    }
                  />
                  <Input
                    type="url"
                    aria-label={`Address of link ${position}`}
                    placeholder="https://"
                    value={link.url}
                    readOnly={pending}
                    onChange={(event) =>
                      changeLink(link.key, { url: event.target.value })
                    }
                  />
                  <Button
                    type="button"
                    size="icon-sm"
                    className="narrow:size-11"
                    aria-label={`Remove link ${position}`}
                    disabled={pending}
                    onClick={() =>
                      setLinks((current) =>
                        current.filter((other) => other.key !== link.key)
                      )
                    }
                  >
                    <XIcon aria-hidden="true" />
                  </Button>
                </div>
              )
            })}
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="justify-self-start narrow:h-11"
              disabled={pending || links.length >= maxLinks}
              onClick={() => {
                const key = nextKey.current
                nextKey.current += 1
                setLinks((current) => [...current, { key, title: "", url: "" }])
              }}
            >
              <PlusIcon aria-hidden="true" />
              Add link
            </Button>
          </fieldset>
          <p className="text-xs text-muted-foreground">
            Everyone in the workspace can read a service you add or edit.
          </p>
          {problem === null ? null : (
            <Alert variant="destructive">
              <AlertDescription>{problem}</AlertDescription>
            </Alert>
          )}
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              aria-disabled={pending}
              onClick={() => {
                if (!pending) onClose()
              }}
            >
              Cancel
            </Button>
            <Button
              type="submit"
              focusableWhenDisabled
              disabled={
                pending || (service === undefined && name.trim() === "")
              }
              aria-busy={pending}
            >
              {service === undefined ? "Add service" : "Save"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
