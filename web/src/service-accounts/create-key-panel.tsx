import { useRouteContext } from "@tanstack/react-router"
import {
  useEffect,
  useId,
  useReducer,
  useRef,
  useState,
  type SubmitEvent,
  type RefObject,
} from "react"
import { useQuery } from "@tanstack/react-query"
import { LoaderCircleIcon } from "lucide-react"

import { CopyButton } from "@/components/copy-button"
import { useDiscardGuard } from "@/components/discard-guard"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { FieldError } from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Switch } from "@/components/ui/switch"
import { roleLabels } from "@/lib/roles"
import { AccountRoleSelect } from "@/users/role-select"
import { SidePanel } from "@/shell/side-panel"

import { managedBySuperusers } from "./reach"
import { accountChanges } from "./account-changes"
import {
  accountWithoutKey,
  emptyKeyPanel,
  keyChoices,
  newAccountChoice,
  reduceKeyPanel,
  type KeyChoices,
  type KeyPanelEvent,
  type KeyPanelState,
} from "./create-key-state"
import {
  accountNameError,
  expiresAtFor,
  expiryOptions,
  keyNameError,
  type ExpiryValue,
} from "./key-status"
import {
  accountProblemText,
  serviceAccountsQuery,
  useCreateKey,
  useCreateServiceAccount,
  useUpdateServiceAccount,
  type ServiceAccount,
} from "./queries"

type Props = {
  onClose: () => void
  nameInput: RefObject<HTMLInputElement | null>
  copyButton: RefObject<HTMLButtonElement | null>
}

const copyButtonClass = "px-2 [&_svg:not([class*='size-'])]:size-[13px]"

const expiryItems = expiryOptions.map(({ value, label }) => ({ value, label }))

type Dispatch = (event: KeyPanelEvent) => void

function useIssueKey(
  state: KeyPanelState,
  { account, role, takesRuns, takesA2ATasks }: KeyChoices,
  dispatch: Dispatch
) {
  const createAccount = useCreateServiceAccount()
  const updateAccount = useUpdateServiceAccount()
  const createKey = useCreateKey()
  const wanted = { role, takesRuns, takesA2ATasks }

  async function createdAccount() {
    const created = await createAccount.mutateAsync({
      name: state.newAccountName,
      role,
    })
    dispatch({ type: "account_created", account: created })
    const changes = accountChanges(created, wanted)
    if (changes !== null) {
      const updated = await updateAccount.mutateAsync({
        id: created.id,
        ...changes,
      })
      dispatch({ type: "account_updated", account: updated })
    }
    return created
  }

  async function updatedAccount(id: string) {
    if (account === undefined) return { id, name: "" }
    const changes = accountChanges(account, wanted)
    if (changes !== null) await updateAccount.mutateAsync({ id, ...changes })
    return account
  }

  return async (choice: string) => {
    const creating = choice === newAccountChoice
    dispatch({ type: "submit_started" })
    let owner: Pick<ServiceAccount, "id" | "name">
    try {
      owner = creating ? await createdAccount() : await updatedAccount(choice)
    } catch (error) {
      dispatch({
        type: "failed",
        problem: accountProblemText(error, {
          ...(creating ? { accountName: state.newAccountName } : {}),
          what: "account",
        }),
      })
      return
    }
    createKey.mutate(
      {
        accountId: owner.id,
        name: state.keyName.trim(),
        expires_at: expiresAtFor(state.expiry),
      },
      {
        onSuccess: (response) =>
          dispatch({
            type: "key_issued",
            token: response.token,
            accountName: owner.name,
            role,
          }),
        onError: (error) =>
          dispatch({
            type: "failed",
            problem: accountProblemText(error, { what: "key" }),
          }),
      }
    )
  }
}

function NameField({
  id,
  label,
  input,
  value,
  problem,
  phase,
  onChange,
}: {
  id: string
  label: string
  input: RefObject<HTMLInputElement | null>
  value: string
  problem: string | null
  phase: KeyPanelState["step"]["phase"]
  onChange: (value: string) => void
}) {
  const invalid = problem !== null
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        ref={input}
        value={value}
        autoComplete="off"
        spellCheck={false}
        disabled={phase === "issued"}
        readOnly={phase === "creating"}
        aria-invalid={invalid}
        aria-describedby={invalid ? `${id}-error` : undefined}
        onChange={(event) => onChange(event.target.value)}
      />
      {invalid ? <FieldError id={`${id}-error`}>{problem}</FieldError> : null}
    </div>
  )
}

function AccountField({
  id,
  accounts,
  choice,
  disabled,
  onChoose,
}: {
  id: string
  accounts: readonly ServiceAccount[]
  choice: string | null
  disabled: boolean
  onChoose: (choice: string) => void
}) {
  const loading = choice === null
  const items = [
    ...accounts.map((account) => ({ value: account.id, label: account.name })),
    { value: newAccountChoice, label: "New service account" },
  ]
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>Service account</Label>
      <Select
        items={items}
        value={choice}
        disabled={disabled}
        onValueChange={(next) => {
          if (next !== null) {
            onChoose(next)
          }
        }}
      >
        <SelectTrigger
          id={id}
          className="w-full"
          aria-busy={loading}
          icon={
            loading ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="size-4 text-muted-foreground motion-safe:animate-spin"
              />
            ) : undefined
          }
        >
          <SelectValue placeholder="Loading service accounts" />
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
  )
}

function TakesField({
  id,
  label,
  checked,
  disabled,
  setInFile,
  onChange,
}: {
  id: string
  label: string
  checked: boolean
  disabled: boolean
  setInFile: boolean
  onChange: (checked: boolean) => void
}) {
  const hintId = `${id}-hint`
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex items-center justify-between gap-3">
        <Label htmlFor={id}>{label}</Label>
        <Switch
          id={id}
          checked={checked}
          disabled={disabled || setInFile}
          aria-describedby={setInFile ? hintId : undefined}
          onCheckedChange={(next) => onChange(next)}
        />
      </div>
      {setInFile ? (
        <p id={hintId} className="text-xs text-muted-foreground">
          Set in the service-accounts file.
        </p>
      ) : null}
    </div>
  )
}

function ExpiryField({
  id,
  value,
  disabled,
  onChoose,
}: {
  id: string
  value: ExpiryValue
  disabled: boolean
  onChoose: (expiry: ExpiryValue) => void
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>Expires</Label>
      <Select
        items={expiryItems}
        value={value}
        disabled={disabled}
        onValueChange={(next) => {
          if (next !== null) {
            onChoose(next)
          }
        }}
      >
        <SelectTrigger id={id} className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent alignItemWithTrigger={false} align="start">
          {expiryItems.map((item) => (
            <SelectItem key={item.value} value={item.value}>
              {item.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}

function FormActions({
  formId,
  submitLabel,
  pending,
  loading,
  onCancel,
}: {
  formId: string
  submitLabel: string
  pending: boolean
  loading: boolean
  onCancel: () => void
}) {
  return (
    <>
      <Button
        type="submit"
        form={formId}
        focusableWhenDisabled
        disabled={pending || loading}
        aria-busy={pending}
      >
        {pending ? (
          <LoaderCircleIcon
            aria-hidden="true"
            className="size-3.5 motion-safe:animate-spin"
          />
        ) : null}
        {submitLabel}
      </Button>
      <Button variant="outline" disabled={pending} onClick={onCancel}>
        Cancel
      </Button>
    </>
  )
}

function IssuedKey({
  step,
  copyButton,
  onCopied,
}: {
  step: Extract<KeyPanelState["step"], { phase: "issued" }>
  copyButton: Props["copyButton"]
  onCopied: () => void
}) {
  const newKeyLabelId = useId()
  return (
    <div className="flex flex-col gap-1.5">
      <p className="text-13">
        <span className="font-medium wrap-anywhere">{step.accountName}</span>
        <span className="text-muted-foreground">
          {" - Role: "}
          {roleLabels[step.role]}
        </span>
      </p>
      <span id={newKeyLabelId} className="text-13 font-medium">
        Your new key
      </span>
      <div className="flex items-center gap-2 rounded-[8px] border border-foreground py-2.5 pr-2.5 pl-3">
        <code className="min-w-0 flex-1 overflow-x-auto font-mono text-xs whitespace-nowrap">
          {step.token}
        </code>
        <CopyButton
          ref={copyButton}
          text={step.token}
          label="Copy key"
          variant="outline"
          size="sm"
          className={copyButtonClass}
          aria-describedby={newKeyLabelId}
          onCopied={onCopied}
        />
      </div>
      <span className="text-xs text-muted-foreground">Shown once</span>
      <pre className="rounded-[8px] border px-3 py-2.5 font-mono text-xs break-all whitespace-pre-wrap">
        export OBSERVEBASE_TOKEN={step.token}
      </pre>
    </div>
  )
}

function shownProblem(
  problem: string | null,
  typed: string,
  submitted: boolean
): string | null {
  return submitted || typed.length > 0 ? problem : null
}

function KeyProblem({
  step,
  keyless,
}: {
  step: KeyPanelState["step"]
  keyless: ServiceAccount | null
}) {
  if (!("problem" in step) || step.problem === null) return null
  return (
    <Alert variant="destructive">
      <AlertDescription>
        {step.problem}
        {keyless === null
          ? null
          : ` The service account ${keyless.name} was created, but it has no key yet.`}
      </AlertDescription>
    </Alert>
  )
}

export function CreateKeyPanel({ onClose, nameInput, copyButton }: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const accountsQuery = useQuery(serviceAccountsQuery())
  const ids = useId()
  const newAccountInput = useRef<HTMLInputElement>(null)

  const [state, dispatch] = useReducer(reduceKeyPanel, emptyKeyPanel)
  const [copied, setCopied] = useState(false)
  const { step, keyName, newAccountName, expiry, submitted } = state

  const choices = keyChoices(
    state,
    (accountsQuery.data ?? []).filter(
      (account) => !managedBySuperusers(account, principal.role)
    ),
    accountsQuery.isPending
  )
  const { choice, role } = choices
  const issueKey = useIssueKey(state, choices, dispatch)
  const creating = choice === newAccountChoice
  const pending = step.phase === "creating"
  const held = pending || step.phase === "issued"
  const fixed = held || choice === null
  const keyless = accountWithoutKey(state)
  const guard = useDiscardGuard({
    unsaved: step.phase === "issued" && !copied,
    title: "Close without copying the key?",
    keep: "Back to the key",
    discard: "Close",
  })

  useEffect(() => {
    if (step.phase === "issued") copyButton.current?.focus()
  }, [step.phase, copyButton])

  const keyNameProblem = keyNameError(keyName)
  const accountNameProblem = creating ? accountNameError(newAccountName) : null

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (held || choice === null) return
    if (keyNameProblem !== null) {
      dispatch({ type: "submit_refused" })
      nameInput.current?.focus()
      return
    }
    if (accountNameProblem !== null) {
      dispatch({ type: "submit_refused" })
      newAccountInput.current?.focus()
      return
    }
    void issueKey(choice)
  }

  const formId = `${ids}-form`

  return (
    <SidePanel
      title="Create key"
      initialFocus={nameInput}
      closeDisabled={pending}
      onClose={() => guard.confirm(onClose)}
      footer={
        step.phase === "issued" ? (
          <Button variant="outline" onClick={() => guard.leave(onClose)}>
            I have copied the key
          </Button>
        ) : (
          <FormActions
            formId={formId}
            submitLabel={
              keyless === null ? "Create key" : "Issue the key again"
            }
            pending={pending}
            loading={choice === null}
            onCancel={onClose}
          />
        )
      }
    >
      <form
        id={formId}
        noValidate
        onSubmit={submit}
        className="flex flex-col gap-4"
      >
        <NameField
          id={`${ids}-key-name`}
          label="Name"
          input={nameInput}
          value={keyName}
          problem={shownProblem(keyNameProblem, keyName, submitted)}
          phase={step.phase}
          onChange={(name) => dispatch({ type: "key_named", name })}
        />
        <AccountField
          id={`${ids}-account`}
          accounts={choices.accounts}
          choice={choice}
          disabled={fixed}
          onChoose={(next) =>
            dispatch({ type: "account_chosen", choice: next })
          }
        />
        {creating ? (
          <NameField
            id={`${ids}-account-name`}
            label="Service account name"
            input={newAccountInput}
            value={newAccountName}
            problem={shownProblem(
              accountNameProblem,
              newAccountName,
              submitted
            )}
            phase={step.phase}
            onChange={(name) => dispatch({ type: "account_named", name })}
          />
        ) : null}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${ids}-role`}>Role</Label>
          <AccountRoleSelect
            viewerRole={principal.role}
            id={`${ids}-role`}
            className="w-full"
            value={role}
            disabled={fixed}
            onValueChange={(next) =>
              dispatch({ type: "role_chosen", role: next })
            }
          />
        </div>
        <TakesField
          id={`${ids}-takes-runs`}
          label="Takes agent runs"
          checked={choices.takesRuns}
          disabled={fixed}
          setInFile={choices.runsSetInFile}
          onChange={(takesRuns) =>
            dispatch({ type: "takes_runs_chosen", takesRuns })
          }
        />
        <TakesField
          id={`${ids}-takes-a2a`}
          label="Takes A2A tasks"
          checked={choices.takesA2ATasks}
          disabled={fixed}
          setInFile={choices.runsSetInFile}
          onChange={(takesA2ATasks) =>
            dispatch({ type: "takes_a2a_chosen", takesA2ATasks })
          }
        />
        <ExpiryField
          id={`${ids}-expires`}
          value={expiry}
          disabled={held}
          onChoose={(next) => dispatch({ type: "expiry_chosen", expiry: next })}
        />
      </form>
      {step.phase === "issued" ? (
        <IssuedKey
          step={step}
          copyButton={copyButton}
          onCopied={() => setCopied(true)}
        />
      ) : null}
      <KeyProblem step={step} keyless={keyless} />
      {guard.dialog}
    </SidePanel>
  )
}
