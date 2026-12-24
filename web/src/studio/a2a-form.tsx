import {
  useId,
  useState,
  type ReactNode,
  type RefObject,
  type SubmitEvent,
} from "react"

import { Alert, AlertDescription } from "@/components/ui/alert"
import { Checkbox } from "@/components/ui/checkbox"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { isOneOf } from "@/lib/parse"

import {
  a2aFormProblems,
  a2aRoles,
  authKindText,
  authKinds,
  secretLabel,
  writeModes,
  type A2AConnection,
  type A2AForm,
  type A2AFormProblems,
} from "./a2a"
import { A2ACardRead, useCardRead } from "./a2a-card-read"

type Props = {
  formId: string
  initial: A2AForm
  stored?: A2AConnection
  serverError: string | null
  firstInputRef?: RefObject<HTMLInputElement | null>
  readsCard?: boolean
  onSubmit: (form: A2AForm) => void
  children?: ReactNode
}

const authValues = authKinds.map((k) => k.value)
const roleValues = a2aRoles.map((r) => r.value)
const writeModeValues = writeModes.map((m) => m.value)

function Field({
  id,
  label,
  error,
  children,
}: {
  id: string
  label: string
  error?: string | undefined
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id} className="text-13 font-medium">
        {label}
      </Label>
      {children}
      {error === undefined ? null : (
        <p id={`${id}-error`} className="text-xs text-destructive">
          {error}
        </p>
      )}
    </div>
  )
}

function keepsStored(form: A2AForm, stored?: A2AConnection): boolean {
  return stored?.secret_set === true && form.authKind === stored.auth_kind
}

export function A2AFormFields({
  formId,
  initial,
  stored,
  serverError,
  firstInputRef,
  readsCard = false,
  onSubmit,
  children,
}: Props) {
  const baseId = useId()
  const cardRead = useCardRead()
  const [form, setForm] = useState(initial)
  const [problems, setProblems] = useState<A2AFormProblems>({})
  const change = (patch: Partial<A2AForm>) =>
    setForm((current) => ({ ...current, ...patch }))

  const readError = readsCard ? cardRead.error : null
  const shownServerError = serverError === readError ? null : serverError

  function submit(event: SubmitEvent) {
    event.preventDefault()
    const found = a2aFormProblems(form, stored)
    setProblems(found)
    if (Object.keys(found).length === 0) onSubmit(form)
  }

  return (
    <form
      id={formId}
      noValidate
      onSubmit={submit}
      className="flex flex-col gap-4"
    >
      <Field
        id={`${baseId}-card`}
        label="Agent card URL"
        error={problems.cardUrl ?? readError ?? undefined}
      >
        <Input
          id={`${baseId}-card`}
          ref={firstInputRef}
          autoComplete="off"
          spellCheck={false}
          placeholder="https://agent.example.com"
          className="font-mono narrow:h-11"
          value={form.cardUrl}
          aria-invalid={problems.cardUrl !== undefined || readError !== null}
          onChange={(event) => {
            change({ cardUrl: event.target.value })
            cardRead.clear()
          }}
          onBlur={() => {
            if (readsCard) cardRead.read(form)
          }}
        />
      </Field>
      {readsCard ? <A2ACardRead read={cardRead} /> : null}
      <Field id={`${baseId}-auth`} label="Sign-in">
        <Select
          items={authKinds}
          value={form.authKind}
          onValueChange={(pick) => {
            if (isOneOf(authValues, pick)) {
              change({ authKind: pick, secret: "", clientId: "" })
            }
          }}
        >
          <SelectTrigger id={`${baseId}-auth`} className="w-full narrow:h-11">
            <SelectValue placeholder={authKindText(null)} />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            {authKinds.map((kind) => (
              <SelectItem key={kind.value} value={kind.value}>
                {kind.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </Field>
      {form.authKind === "oauth2_client_credentials" ? (
        <Field
          id={`${baseId}-client`}
          label="Client ID"
          error={problems.clientId}
        >
          <Input
            id={`${baseId}-client`}
            placeholder={
              stored?.auth_kind === form.authKind ? "Stored" : undefined
            }
            autoComplete="off"
            spellCheck={false}
            className="font-mono narrow:h-11"
            value={form.clientId}
            aria-invalid={problems.clientId !== undefined}
            onChange={(event) => change({ clientId: event.target.value })}
          />
        </Field>
      ) : null}
      {form.authKind === "" ? null : (
        <Field
          id={`${baseId}-secret`}
          label={secretLabel(form.authKind)}
          error={problems.secret}
        >
          <Input
            id={`${baseId}-secret`}
            placeholder={keepsStored(form, stored) ? "Stored" : undefined}
            type="password"
            autoComplete="off"
            spellCheck={false}
            className="font-mono narrow:h-11"
            value={form.secret}
            aria-invalid={problems.secret !== undefined}
            onChange={(event) => change({ secret: event.target.value })}
          />
        </Field>
      )}
      <Field id={`${baseId}-role`} label="Role in this workspace">
        <Select
          items={a2aRoles}
          value={form.role}
          onValueChange={(pick) => {
            if (isOneOf(roleValues, pick)) change({ role: pick })
          }}
        >
          <SelectTrigger id={`${baseId}-role`} className="w-full narrow:h-11">
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} align="start">
            {a2aRoles.map((role) => (
              <SelectItem key={role.value} value={role.value}>
                {role.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </Field>
      <div className="flex flex-col gap-1.5">
        <p id={`${baseId}-changes`} className="text-13 font-medium">
          Its changes
        </p>
        <RadioGroup
          aria-labelledby={`${baseId}-changes`}
          value={form.writeMode}
          onValueChange={(value) => {
            if (isOneOf(writeModeValues, value)) change({ writeMode: value })
          }}
        >
          {writeModes.map((mode) => (
            <label
              key={mode.value}
              className="flex min-h-8 cursor-pointer items-center gap-2.5 text-13 narrow:min-h-11"
            >
              <RadioGroupItem value={mode.value} />
              {mode.label}
            </label>
          ))}
        </RadioGroup>
      </div>
      <label className="flex min-h-8 cursor-pointer items-center gap-2.5 text-13 narrow:min-h-11">
        <Checkbox
          checked={form.allowPrivate}
          onCheckedChange={(checked) => {
            change({ allowPrivate: checked })
            if (readsCard && cardRead.attempted) {
              cardRead.read({ cardUrl: form.cardUrl, allowPrivate: checked })
            }
          }}
        />
        Allow private network addresses
      </label>
      {children}
      {shownServerError === null ? null : (
        <Alert variant="destructive">
          <AlertDescription>{shownServerError}</AlertDescription>
        </Alert>
      )}
    </form>
  )
}
