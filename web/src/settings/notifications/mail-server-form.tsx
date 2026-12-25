import {
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type SubmitEvent,
} from "react"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { ApiError } from "@/api/errors"
import { DomainNotAllowed } from "@/settings/domain-not-allowed"

import {
  inputOf,
  keepsPassword,
  mailServerBody,
  mailServerProblems,
  mailServerProblemText,
  securityLabels,
  type MailServerInput,
  type MailServerProblems,
} from "./mail-server"
import {
  useRemoveMailServer,
  useSetMailServer,
  type MailServer,
} from "./queries"

function Field({
  label,
  problem,
  ...input
}: { label: string; problem: string | undefined } & ComponentProps<
  typeof Input
>) {
  const id = useId()
  return (
    <div className="flex min-w-0 flex-1 basis-56 flex-col gap-1.5">
      <Label htmlFor={id} className="text-13 font-medium">
        {label}
      </Label>
      <Input
        id={id}
        className="narrow:h-11"
        spellCheck={false}
        autoComplete="off"
        aria-invalid={problem !== undefined}
        aria-describedby={problem === undefined ? undefined : `${id}-error`}
        {...input}
      />
      {problem === undefined ? null : (
        <p id={`${id}-error`} className="text-xs text-destructive">
          {problem}
        </p>
      )}
    </div>
  )
}

const securities = ["starttls", "tls", "none"] as const

export function MailServerForm({ server }: { server: MailServer | null }) {
  const id = useId()
  const save = useSetMailServer()
  const remove = useRemoveMailServer()
  const [values, setValues] = useState(() => inputOf(server))
  const [problems, setProblems] = useState<MailServerProblems>({})
  const allowButton = useRef<HTMLButtonElement>(null)
  const alertBox = useRef<HTMLDivElement>(null)
  const busy = save.isPending || remove.isPending
  const failure = save.error ?? remove.error
  const domainBlocked =
    failure instanceof ApiError &&
    failure.code === "outbound_domain_not_allowed"

  useEffect(() => {
    if (failure === null) return
    if (domainBlocked) allowButton.current?.focus()
    else alertBox.current?.focus()
  }, [failure, domainBlocked])

  function change(next: Partial<MailServerInput>) {
    setValues((current) => ({ ...current, ...next }))
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (busy) return
    const found = mailServerProblems(server, values)
    setProblems(found)
    if (Object.keys(found).length > 0) return
    remove.reset()
    save.mutate(mailServerBody(values), {
      onSuccess: (saved) => {
        setValues(inputOf(saved))
        toast.success("Saved the mail server")
      },
    })
  }

  function clear() {
    save.reset()
    remove.mutate(undefined, {
      onSuccess: () => {
        setValues(inputOf(null))
        setProblems({})
        toast.success("Removed the mail server")
      },
    })
  }

  return (
    <form noValidate onSubmit={submit} className="flex flex-col gap-4 p-4">
      {failure === null || domainBlocked ? null : (
        <Alert ref={alertBox} variant="destructive" tabIndex={-1}>
          <AlertDescription>{mailServerProblemText(failure)}</AlertDescription>
        </Alert>
      )}
      <div className="flex flex-wrap gap-4">
        <Field
          label="Server"
          placeholder="smtp.example.com"
          value={values.host}
          problem={problems.host}
          onChange={(event) => change({ host: event.target.value })}
        />
        <Field
          label="Port"
          inputMode="numeric"
          value={values.port}
          problem={problems.port}
          onChange={(event) => change({ port: event.target.value })}
        />
      </div>
      {domainBlocked ? (
        <DomainNotAllowed
          id={`${id}-domain`}
          host={save.variables?.host ?? null}
          allowRef={allowButton}
          onAllowed={() => save.reset()}
        />
      ) : null}
      <fieldset>
        <legend className="mb-1.5 text-13 font-medium">Encryption</legend>
        <RadioGroup
          value={values.security}
          onValueChange={(next) => {
            const security = securities.find((entry) => entry === next)
            if (security) change({ security })
          }}
        >
          {securities.map((security) => (
            <label
              key={security}
              className="flex items-center gap-2 narrow:min-h-11"
            >
              <RadioGroupItem value={security} />
              <span className="text-13">{securityLabels[security]}</span>
            </label>
          ))}
        </RadioGroup>
      </fieldset>
      {values.security === "none" ? null : (
        <div className="flex flex-wrap gap-4">
          <Field
            label="Username"
            value={values.username}
            problem={problems.username}
            onChange={(event) => change({ username: event.target.value })}
          />
          <Field
            label="Password"
            type="password"
            autoComplete="new-password"
            placeholder={
              keepsPassword(server, values) ? "Leave empty to keep it" : ""
            }
            value={values.password}
            problem={problems.password}
            onChange={(event) => change({ password: event.target.value })}
          />
        </div>
      )}
      <div className="flex">
        <Field
          label="Send from"
          placeholder="alerts@example.com"
          value={values.from}
          problem={problems.from}
          onChange={(event) => change({ from: event.target.value })}
        />
      </div>
      <label className="flex min-h-8 cursor-pointer items-center gap-2.5 text-13 narrow:min-h-11">
        <Checkbox
          checked={values.allowPrivate}
          onCheckedChange={(checked) => change({ allowPrivate: checked })}
        />
        Allow private network addresses
      </label>
      <div className="flex flex-wrap gap-2">
        <Button
          type="submit"
          className="narrow:h-11"
          disabled={busy}
          focusableWhenDisabled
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
        {server === null ? null : (
          <Button
            variant="outline"
            className="narrow:h-11"
            disabled={busy}
            focusableWhenDisabled
            aria-busy={remove.isPending}
            onClick={clear}
          >
            Remove mail server
          </Button>
        )}
      </div>
    </form>
  )
}
