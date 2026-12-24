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
import { roleLabels, type Role } from "@/lib/roles"
import { AccountRoleSelect } from "@/users/role-select"
import { SidePanel } from "@/shell/side-panel"

import { managedBySuperusers } from "./reach"
import { accountChanges } from "./account-changes"
import {
  accountWithoutKey,
  emptyKeyPanel,
  reduceKeyPanel,
} from "./create-key-state"
import {
  accountNameError,
  expiresAtFor,
  expiryOptions,
  keyNameError,
} from "./key-status"
import {
  accountProblemText,
  serviceAccountsQuery,
  useCreateKey,
  useCreateServiceAccount,
  useUpdateServiceAccount,
} from "./queries"

type Props = {
  onClose: () => void
  nameInput: RefObject<HTMLInputElement | null>
  copyButton: RefObject<HTMLButtonElement | null>
}

const newAccountChoice = "new"

const newAccountRole: Role = "editor"

const copyButtonClass = "px-2 [&_svg:not([class*='size-'])]:size-[13px]"

const expiryItems = expiryOptions.map(({ value, label }) => ({ value, label }))

export function CreateKeyPanel({ onClose, nameInput, copyButton }: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const accountsQuery = useQuery(serviceAccountsQuery())
  const createAccount = useCreateServiceAccount()
  const updateAccount = useUpdateServiceAccount()
  const createKey = useCreateKey()
  const ids = useId()
  const newAccountInput = useRef<HTMLInputElement>(null)

  const [state, dispatch] = useReducer(reduceKeyPanel, emptyKeyPanel)
  const [copied, setCopied] = useState(false)
  const {
    step,
    keyName,
    accountChoice,
    newAccountName,
    roleChoice,
    takesRunsChoice,
    takesA2AChoice,
    expiry,
    submitted,
    createdAccount,
  } = state

  const loaded = (accountsQuery.data ?? []).filter(
    (account) => !managedBySuperusers(account, principal.role)
  )
  const accounts = (
    createdAccount !== null &&
    !loaded.some((account) => account.id === createdAccount.id)
      ? [...loaded, createdAccount]
      : loaded
  ).toSorted((a, b) => a.name.localeCompare(b.name))
  const choice =
    accountChoice ?? (accountsQuery.isPending ? null : newAccountChoice)
  const accountItems = [
    ...accounts.map((account) => ({ value: account.id, label: account.name })),
    { value: newAccountChoice, label: "New service account" },
  ]
  const creating = choice === newAccountChoice
  const loadingAccounts = choice === null
  const locked = step.phase === "issued"
  const pending = step.phase === "creating"
  const keyless = accountWithoutKey(state)
  const guard = useDiscardGuard({
    unsaved: locked && !copied,
    title: "Close without copying the key?",
    keep: "Back to the key",
    discard: "Close",
  })
  const problem =
    step.phase === "form" || step.phase === "partly_done" ? step.problem : null
  const chosenAccount = accounts.find((account) => account.id === choice)
  const accountRole = creating
    ? newAccountRole
    : (chosenAccount?.role ?? newAccountRole)
  const role = roleChoice ?? accountRole
  const accountTakesRuns = creating
    ? false
    : (chosenAccount?.takes_runs ?? false)
  const takesRuns = takesRunsChoice ?? accountTakesRuns
  const takesRunsLocked = !creating && chosenAccount?.provisioned === true
  const takesA2ATasks =
    takesA2AChoice ??
    (creating ? false : (chosenAccount?.takes_a2a_tasks ?? false))

  useEffect(() => {
    if (step.phase === "issued") copyButton.current?.focus()
  }, [step.phase, copyButton])

  const keyNameProblem = keyNameError(keyName)
  const accountNameProblem = creating ? accountNameError(newAccountName) : null
  const showKeyNameError =
    keyNameProblem !== null && (submitted || keyName.length > 0)
  const showAccountNameError =
    accountNameProblem !== null && (submitted || newAccountName.length > 0)

  async function submit(event: SubmitEvent) {
    event.preventDefault()
    if (pending || locked || loadingAccounts) return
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
    dispatch({ type: "submit_started" })
    let accountId = choice
    let accountName = chosenAccount?.name ?? ""
    if (creating) {
      try {
        const account = await createAccount.mutateAsync({
          name: newAccountName,
          role,
        })
        accountId = account.id
        accountName = account.name
        dispatch({ type: "account_created", account })
        const changes = accountChanges(account, {
          role,
          takesRuns,
          takesA2ATasks,
        })
        if (changes !== null) {
          const updated = await updateAccount.mutateAsync({
            id: account.id,
            ...changes,
          })
          dispatch({ type: "account_updated", account: updated })
        }
      } catch (error) {
        dispatch({
          type: "failed",
          problem: accountProblemText(error, {
            accountName: newAccountName,
            what: "account",
          }),
        })
        return
      }
    } else if (chosenAccount !== undefined) {
      const changes = accountChanges(chosenAccount, {
        role,
        takesRuns,
        takesA2ATasks,
      })
      try {
        if (changes !== null) {
          await updateAccount.mutateAsync({ id: chosenAccount.id, ...changes })
        }
      } catch (error) {
        dispatch({
          type: "failed",
          problem: accountProblemText(error, { what: "account" }),
        })
        return
      }
    }
    createKey.mutate(
      { accountId, name: keyName.trim(), expires_at: expiresAtFor(expiry) },
      {
        onSuccess: (response) =>
          dispatch({
            type: "key_issued",
            token: response.token,
            accountName,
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

  const keyNameErrorId = `${ids}-key-name-error`
  const accountNameErrorId = `${ids}-account-name-error`
  const formId = `${ids}-form`
  const newKeyLabelId = `${ids}-new-key-label`

  return (
    <SidePanel
      title="Create key"
      initialFocus={nameInput}
      closeDisabled={pending}
      onClose={() => guard.confirm(onClose)}
      footer={
        locked ? (
          <Button variant="outline" onClick={() => guard.leave(onClose)}>
            I have copied the key
          </Button>
        ) : (
          <>
            <Button
              type="submit"
              form={formId}
              focusableWhenDisabled
              disabled={pending || loadingAccounts}
              aria-busy={pending}
            >
              {pending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="size-3.5 motion-safe:animate-spin"
                />
              ) : null}
              {keyless === null ? "Create key" : "Issue the key again"}
            </Button>
            <Button variant="outline" disabled={pending} onClick={onClose}>
              Cancel
            </Button>
          </>
        )
      }
    >
      <form
        id={formId}
        noValidate
        onSubmit={(event) => void submit(event)}
        className="flex flex-col gap-4"
      >
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${ids}-key-name`}>Name</Label>
          <Input
            id={`${ids}-key-name`}
            ref={nameInput}
            value={keyName}
            autoComplete="off"
            spellCheck={false}
            disabled={locked}
            readOnly={pending}
            aria-invalid={showKeyNameError}
            aria-describedby={showKeyNameError ? keyNameErrorId : undefined}
            onChange={(event) =>
              dispatch({ type: "key_named", name: event.target.value })
            }
          />
          {showKeyNameError ? (
            <FieldError id={keyNameErrorId}>{keyNameProblem}</FieldError>
          ) : null}
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${ids}-account`}>Service account</Label>
          <Select
            items={accountItems}
            value={choice}
            disabled={locked || pending || loadingAccounts}
            onValueChange={(next) => {
              if (next !== null) {
                dispatch({ type: "account_chosen", choice: next })
              }
            }}
          >
            <SelectTrigger
              id={`${ids}-account`}
              className="w-full"
              aria-busy={loadingAccounts}
              icon={
                loadingAccounts ? (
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
              {accountItems.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        {creating ? (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor={`${ids}-account-name`}>Service account name</Label>
            <Input
              id={`${ids}-account-name`}
              ref={newAccountInput}
              value={newAccountName}
              autoComplete="off"
              spellCheck={false}
              disabled={locked}
              readOnly={pending}
              aria-invalid={showAccountNameError}
              aria-describedby={
                showAccountNameError ? accountNameErrorId : undefined
              }
              onChange={(event) =>
                dispatch({ type: "account_named", name: event.target.value })
              }
            />
            {showAccountNameError ? (
              <FieldError id={accountNameErrorId}>
                {accountNameProblem}
              </FieldError>
            ) : null}
          </div>
        ) : null}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${ids}-role`}>Role</Label>
          <AccountRoleSelect
            viewerRole={principal.role}
            id={`${ids}-role`}
            className="w-full"
            value={role}
            disabled={locked || pending || loadingAccounts}
            onValueChange={(next) =>
              dispatch({ type: "role_chosen", role: next })
            }
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center justify-between gap-3">
            <Label htmlFor={`${ids}-takes-runs`}>Takes agent runs</Label>
            <Switch
              id={`${ids}-takes-runs`}
              checked={takesRuns}
              disabled={locked || pending || loadingAccounts || takesRunsLocked}
              aria-describedby={
                takesRunsLocked ? `${ids}-takes-runs-hint` : undefined
              }
              onCheckedChange={(next) =>
                dispatch({ type: "takes_runs_chosen", takesRuns: next })
              }
            />
          </div>
          {takesRunsLocked ? (
            <p
              id={`${ids}-takes-runs-hint`}
              className="text-xs text-muted-foreground"
            >
              Set in the service-accounts file.
            </p>
          ) : null}
        </div>
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center justify-between gap-3">
            <Label htmlFor={`${ids}-takes-a2a`}>Takes A2A tasks</Label>
            <Switch
              id={`${ids}-takes-a2a`}
              checked={takesA2ATasks}
              disabled={locked || pending || loadingAccounts || takesRunsLocked}
              aria-describedby={
                takesRunsLocked ? `${ids}-takes-a2a-hint` : undefined
              }
              onCheckedChange={(next) =>
                dispatch({ type: "takes_a2a_chosen", takesA2ATasks: next })
              }
            />
          </div>
          {takesRunsLocked ? (
            <p
              id={`${ids}-takes-a2a-hint`}
              className="text-xs text-muted-foreground"
            >
              Set in the service-accounts file.
            </p>
          ) : null}
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor={`${ids}-expires`}>Expires</Label>
          <Select
            items={expiryItems}
            value={expiry}
            disabled={locked || pending}
            onValueChange={(next) => {
              if (next !== null) {
                dispatch({ type: "expiry_chosen", expiry: next })
              }
            }}
          >
            <SelectTrigger id={`${ids}-expires`} className="w-full">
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
      </form>
      {step.phase === "issued" ? (
        <div className="flex flex-col gap-1.5">
          <p className="text-13">
            <span className="font-medium wrap-anywhere">
              {step.accountName}
            </span>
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
              onCopied={() => setCopied(true)}
            />
          </div>
          <span className="text-xs text-muted-foreground">Shown once</span>
          <pre className="rounded-[8px] border px-3 py-2.5 font-mono text-xs break-all whitespace-pre-wrap">
            export OBSERVEBASE_TOKEN={step.token}
          </pre>
        </div>
      ) : null}
      {problem !== null ? (
        <Alert variant="destructive">
          <AlertDescription>
            {problem}
            {keyless === null
              ? null
              : ` The service account ${keyless.name} was created, but it has no key yet.`}
          </AlertDescription>
        </Alert>
      ) : null}
      {guard.dialog}
    </SidePanel>
  )
}
