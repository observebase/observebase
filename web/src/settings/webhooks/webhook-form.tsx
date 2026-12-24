import {
  useEffect,
  useId,
  useRef,
  useState,
  type SubmitEvent,
  type RefObject,
} from "react"
import { ChevronDownIcon, LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"

import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { cn } from "@/lib/utils"
import { domainProblems, useAllowDomain } from "@/settings/outbound-domains"

import {
  eventTypeGroups,
  eventTypeLabels,
  groupCountText,
  openGroupPrefixes,
  toggleEventType,
  toggleGroup,
  type ActivityType,
} from "./event-types"
import {
  isDomainNotAllowed,
  trimWebhook,
  webhookProblems,
  webhookProblemText,
  type WebhookFormat,
  type WebhookInput,
  type WebhookProblems,
} from "./webhook-problems"

type Props = {
  formId: string
  initial?: WebhookInput | undefined
  serverError: unknown
  onAllowed: () => void
  onSubmit: (input: WebhookInput) => void
  firstInputRef: RefObject<HTMLInputElement | null>
}

const empty: WebhookInput = {
  name: "",
  url: "",
  format: "generic",
  events: [],
}

const formats: { value: WebhookFormat; label: string }[] = [
  { value: "generic", label: "Signed JSON" },
  { value: "slack", label: "Slack" },
  { value: "teams", label: "Microsoft Teams" },
]

function hostOf(url: string): string | null {
  try {
    return new URL(url.trim()).hostname
  } catch {
    return null
  }
}

function DomainNotAllowed({
  id,
  url,
  allowRef,
  onAllowed,
}: {
  id: string
  url: string
  allowRef: RefObject<HTMLButtonElement | null>
  onAllowed: () => void
}) {
  const allow = useAllowDomain()
  const host = hostOf(url)
  return (
    <div id={id} className="flex flex-col items-start gap-1.5">
      <p role="alert" className="text-xs text-destructive">
        {host ?? "This domain"} is not on the outbound allowlist.
        {allow.isError ? ` ${problemText(allow.error, domainProblems)}` : null}
      </p>
      {host === null ? null : (
        <Button
          ref={allowRef}
          type="button"
          variant="outline"
          size="sm"
          disabled={allow.isPending}
          aria-busy={allow.isPending}
          onClick={() =>
            allow.mutate(host, {
              onSuccess: () => {
                toast.success(`Allowed ${host}`)
                onAllowed()
              },
            })
          }
        >
          {allow.isPending ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="motion-safe:animate-spin"
            />
          ) : null}
          Allow {host}
        </Button>
      )}
    </div>
  )
}

function ServerProblem({
  error,
  alertRef,
}: {
  error: unknown
  alertRef: RefObject<HTMLDivElement | null>
}) {
  return (
    <Alert ref={alertRef} variant="destructive" tabIndex={-1}>
      <AlertDescription>{webhookProblemText(error)}</AlertDescription>
    </Alert>
  )
}

export function WebhookForm({
  formId,
  initial = empty,
  serverError,
  onAllowed,
  onSubmit,
  firstInputRef,
}: Props) {
  const baseId = useId()
  const alertBox = useRef<HTMLDivElement>(null)
  const allowButton = useRef<HTMLButtonElement>(null)
  const domainBlocked = isDomainNotAllowed(serverError)
  const [values, setValues] = useState(initial)
  const [sentUrl, setSentUrl] = useState(initial.url)
  const [problems, setProblems] = useState<WebhookProblems>({})
  const [open, setOpen] = useState(
    () => new Set(openGroupPrefixes(initial.events))
  )

  useEffect(() => {
    if (serverError === null || serverError === undefined) return
    if (isDomainNotAllowed(serverError)) allowButton.current?.focus()
    else alertBox.current?.focus()
  }, [serverError])

  function submit(event: SubmitEvent) {
    event.preventDefault()
    const found = webhookProblems(values)
    setProblems(found)
    if (Object.keys(found).length > 0) return
    setSentUrl(values.url)
    onSubmit(trimWebhook(values))
  }

  function change(next: Partial<WebhookInput>) {
    setValues((current) => ({ ...current, ...next }))
  }

  function toggleOpen(prefix: string) {
    setOpen((current) => {
      const next = new Set(current)
      if (next.has(prefix)) next.delete(prefix)
      else next.add(prefix)
      return next
    })
  }

  const nameId = `${baseId}-name`
  const urlId = `${baseId}-url`
  const eventsId = `${baseId}-events`

  return (
    <form
      id={formId}
      noValidate
      onSubmit={submit}
      className="flex flex-col gap-4"
    >
      {serverError === null ||
      serverError === undefined ||
      domainBlocked ? null : (
        <ServerProblem error={serverError} alertRef={alertBox} />
      )}
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={nameId} className="text-13 font-medium">
          Name
        </Label>
        <Input
          id={nameId}
          ref={firstInputRef}
          className="narrow:h-11"
          autoComplete="off"
          placeholder="Failed runs"
          value={values.name}
          aria-invalid={problems.name !== undefined}
          aria-describedby={
            problems.name === undefined ? undefined : `${nameId}-error`
          }
          onChange={(event) => change({ name: event.target.value })}
        />
        {problems.name === undefined ? null : (
          <p id={`${nameId}-error`} className="text-xs text-destructive">
            {problems.name}
          </p>
        )}
      </div>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={urlId} className="text-13 font-medium">
          Address
        </Label>
        <Input
          id={urlId}
          autoComplete="off"
          spellCheck={false}
          placeholder="https://hooks.example.com/observebase"
          className="font-mono narrow:h-11"
          value={values.url}
          aria-invalid={problems.url !== undefined || domainBlocked}
          aria-describedby={
            problems.url === undefined && !domainBlocked
              ? undefined
              : `${urlId}-error`
          }
          onChange={(event) => change({ url: event.target.value })}
        />
        {problems.url !== undefined ? (
          <p id={`${urlId}-error`} className="text-xs text-destructive">
            {problems.url}
          </p>
        ) : domainBlocked ? (
          <DomainNotAllowed
            id={`${urlId}-error`}
            url={sentUrl}
            allowRef={allowButton}
            onAllowed={onAllowed}
          />
        ) : null}
      </div>
      <fieldset className="flex flex-col gap-1.5">
        <legend className="mb-1.5 text-13 font-medium">Message</legend>
        <RadioGroup
          value={values.format}
          onValueChange={(next) => {
            const format = formats.find((entry) => entry.value === next)
            if (format) change({ format: format.value })
          }}
        >
          {formats.map((format) => (
            <label
              key={format.value}
              className="flex items-center gap-2 narrow:min-h-11"
            >
              <RadioGroupItem value={format.value} />
              <span className="text-13">{format.label}</span>
            </label>
          ))}
        </RadioGroup>
      </fieldset>
      <fieldset
        aria-describedby={
          problems.events === undefined ? undefined : `${eventsId}-error`
        }
        className="flex flex-col"
      >
        <legend className="mb-1.5 text-13 font-medium">Events to send</legend>
        <div className="flex flex-col divide-y rounded-control border">
          {eventTypeGroups.map((group) => {
            const chosen = group.types.filter((type) =>
              values.events.includes(type)
            )
            const all = chosen.length === group.types.length
            const expanded = open.has(group.prefix)
            const listId = `${baseId}-list-${group.prefix}`
            return (
              <div key={group.prefix}>
                <div className="flex min-h-9 items-center gap-2 px-2.5 narrow:min-h-11">
                  <Checkbox
                    id={`${baseId}-group-${group.prefix}`}
                    checked={all}
                    indeterminate={chosen.length > 0 && !all}
                    onCheckedChange={(on) =>
                      change({ events: toggleGroup(values.events, group, on) })
                    }
                  />
                  <Label
                    htmlFor={`${baseId}-group-${group.prefix}`}
                    className="text-13 font-medium"
                  >
                    {group.label}
                  </Label>
                  <span className="ml-auto text-xs text-muted-foreground">
                    {groupCountText(values.events, group)}
                  </span>
                  <Button
                    type="button"
                    size="icon-sm"
                    className="narrow:size-11"
                    aria-expanded={expanded}
                    aria-controls={listId}
                    aria-label={`Show ${group.label} events`}
                    onClick={() => toggleOpen(group.prefix)}
                  >
                    <ChevronDownIcon
                      aria-hidden="true"
                      className={cn(expanded && "rotate-180")}
                    />
                  </Button>
                </div>
                {expanded ? (
                  <div
                    id={listId}
                    className="flex flex-col pr-2.5 pb-2 pl-[34px]"
                  >
                    {group.types.map((type: ActivityType) => (
                      <div
                        key={type}
                        className="flex min-h-7 items-center gap-2 narrow:min-h-11"
                      >
                        <Checkbox
                          id={`${baseId}-${type}`}
                          checked={values.events.includes(type)}
                          onCheckedChange={(on) =>
                            change({
                              events: toggleEventType(values.events, type, on),
                            })
                          }
                        />
                        <Label
                          htmlFor={`${baseId}-${type}`}
                          className="text-13"
                        >
                          {eventTypeLabels[type]}
                        </Label>
                      </div>
                    ))}
                  </div>
                ) : null}
              </div>
            )
          })}
        </div>
        {problems.events === undefined ? null : (
          <p
            id={`${eventsId}-error`}
            className="mt-1.5 text-xs text-destructive"
          >
            {problems.events}
          </p>
        )}
      </fieldset>
    </form>
  )
}
