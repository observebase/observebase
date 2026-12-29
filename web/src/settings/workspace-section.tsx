import {
  useId,
  useState,
  type ChangeEvent,
  type ReactNode,
  type SubmitEvent,
} from "react"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { LoaderCircleIcon, LockIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { useDiscardGuard } from "@/components/discard-guard"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  FieldError,
  focusFirstInvalid,
  invalidProps,
} from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { UnitInput } from "@/components/ui/unit-input"
import { edition } from "@/edition"
import { couldNotLoad } from "@/lib/copy"

import { FeaturesCard } from "./features-card"
import { SettingsCard, SettingsProblem, SettingsRow } from "./settings-card"
import { SettingsOverview } from "./settings-overview"
import { SettingsSection } from "./settings-section"
import {
  changeOf,
  fieldsOf,
  formOf,
  problemsOf,
  useSaveWorkspaceSettings,
  workspaceSettingsProblems,
  workspaceSettingsQuery,
  partFields,
  type FieldId,
  type Form,
  type FormPart,
  type WorkspaceSettings,
} from "./workspace-settings"

const partCard: Record<FormPart, { title: string }> = {
  general: { title: "Retention" },
  agents: { title: "Limits" },
  runs: { title: "Limits" },
}

export function GeneralSection() {
  const { principal } = useRouteContext({ from: "/_authed" })
  if (principal.role === "auditor") return <SettingsOverview />
  return (
    <SettingsSection title="General">
      <WorkspaceSettingsForm part="general" />
      <FeaturesCard />
    </SettingsSection>
  )
}

export function WorkspaceSettingsForm({ part }: { part: FormPart }) {
  const query = useQuery(workspaceSettingsQuery())
  const workspace = query.data
  const card = partCard[part]
  if (query.isError && workspace === undefined) {
    return (
      <SettingsCard title={card.title}>
        <SettingsProblem
          title={couldNotLoad("the settings")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </SettingsCard>
    )
  }
  if (workspace === undefined) {
    return (
      <SettingsCard title={card.title}>
        <SettingsRow label="Loading">
          <Skeleton className="h-4 w-32" />
        </SettingsRow>
      </SettingsCard>
    )
  }
  return <SettingsForm key={workspace.id} workspace={workspace} part={part} />
}

function EnvironmentNote({ name }: { name: string | null }) {
  return (
    <Badge className="h-auto min-h-6 max-w-full">
      <LockIcon aria-hidden="true" className="flex-none" />
      <span>Set by the server</span>
      {name === null ? null : (
        <span className="font-mono break-all">{name}</span>
      )}
    </Badge>
  )
}

const limitWords = {
  discard: "Discard changes to the limits?",
  saved: "Saved the agent limits",
}

const partWords: Record<
  FormPart,
  { form: string; discard: string; saved: string }
> = {
  general: {
    form: "General settings",
    discard: "Discard changes to the settings?",
    saved: "Saved the settings",
  },
  agents: { form: "Agent limits", ...limitWords },
  runs: { form: "Run limits", ...limitWords },
}

function SettingsForm({
  workspace,
  part,
}: {
  workspace: WorkspaceSettings
  part: FormPart
}) {
  const save = useSaveWorkspaceSettings()
  const words = partWords[part]
  const [draft, setDraft] = useState<Form | null>(null)
  const [submitted, setSubmitted] = useState(false)
  const saved = formOf(workspace)
  const form = draft ?? saved
  const fields = fieldsOf(workspace)
  const shown = partFields[part].filter(
    (id) => id !== "name" || edition.namesWorkspace
  )
  const problems = problemsOf(workspace, form, shown)
  const change = changeOf(workspace, form, shown)
  const blocked = Object.keys(problems).length > 0
  const guard = useDiscardGuard({
    unsaved: shown.some((id) => form[id] !== saved[id]),
    title: words.discard,
  })

  function edit(id: FieldId, value: string) {
    setDraft({ ...form, [id]: value })
  }

  function discard() {
    setDraft(null)
    setSubmitted(false)
  }

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault()
    setSubmitted(true)
    if (blocked) {
      focusFirstInvalid(event.currentTarget)
      return
    }
    if (change === null) return
    save.mutate(change, {
      onSuccess: () => {
        setDraft(null)
        setSubmitted(false)
        toast.success(words.saved)
      },
      onError: (error) =>
        toast.error(problemText(error, workspaceSettingsProblems)),
    })
  }

  const field = (
    id: FieldId,
    label: string,
    options: {
      prefix?: string
      suffix?: string
      placeholder?: string
      inputMode?: "numeric" | "decimal"
    } = {}
  ): ReactNode => (
    <FieldRow
      key={id}
      id={id}
      label={label}
      value={form[id]}
      locked={fields[id].locked}
      environment={fields[id].environment}
      problem={submitted || draft !== null ? (problems[id] ?? null) : null}
      onChange={(value) => edit(id, value)}
      {...options}
    />
  )

  return (
    <form
      onSubmit={submit}
      noValidate
      aria-label={words.form}
      className="flex flex-col gap-4"
    >
      {part === "general" ? (
        <>
          {edition.namesWorkspace ? (
            <SettingsCard title="Workspace">
              {field("name", "Name")}
            </SettingsCard>
          ) : null}
          <SettingsCard title="Retention">
            {field("retention", "Activity log", {
              suffix: "days",
              inputMode: "numeric",
            })}
            <SettingsRow
              label="Audit trail"
              note={<EnvironmentNote name={null} />}
            >
              Kept for as long as the server&apos;s environment says
            </SettingsRow>
          </SettingsCard>
        </>
      ) : (
        <SettingsCard title="Limits">
          {part === "agents"
            ? field("dailySpend", "Spend a day", {
                prefix: "$",
                inputMode: "decimal",
                placeholder: "No limit",
              })
            : null}
          {part === "agents"
            ? field("runSpend", "Spend a run", {
                prefix: "$",
                inputMode: "decimal",
                placeholder: "No limit",
              })
            : null}
          {part === "agents"
            ? field("modelCalls", "Model calls a run", {
                inputMode: "numeric",
                placeholder: "No limit",
              })
            : null}
          {field("runTimeout", "Run time limit", {
            suffix: "minutes",
            inputMode: "numeric",
            placeholder: "No limit",
          })}
        </SettingsCard>
      )}
      <div className="flex justify-end gap-2">
        <Button
          type="button"
          variant="outline"
          onClick={discard}
          disabled={draft === null || save.isPending}
        >
          Discard
        </Button>
        <Button
          type="submit"
          aria-busy={save.isPending}
          disabled={change === null || save.isPending}
        >
          {save.isPending ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="motion-safe:animate-spin"
            />
          ) : null}
          Save changes
        </Button>
      </div>
      {guard.dialog}
    </form>
  )
}

function FieldRow({
  id,
  label,
  value,
  locked,
  environment,
  problem,
  prefix,
  suffix,
  placeholder,
  inputMode,
  onChange,
}: {
  id: FieldId
  label: string
  value: string
  locked: boolean
  environment: string | null
  problem: string | null
  prefix?: string
  suffix?: string
  placeholder?: string
  inputMode?: "numeric" | "decimal"
  onChange: (value: string) => void
}) {
  const base = useId()
  const describedBy = `${base}-${id}`
  const control = {
    "aria-label": label,
    ...invalidProps(describedBy, problem),
    value,
    disabled: locked,
    inputMode,
    placeholder,
    autoComplete: "off",
    onChange: (event: ChangeEvent<HTMLInputElement>) =>
      onChange(event.target.value),
  }
  const note =
    environment !== null ? <EnvironmentNote name={environment} /> : undefined
  return (
    <SettingsRow label={label} note={note}>
      <div className="flex max-w-[320px] flex-col gap-1">
        {prefix === undefined && suffix === undefined ? (
          <Input {...control} />
        ) : (
          <UnitInput prefix={prefix} suffix={suffix} {...control} />
        )}
        {problem === null ? null : (
          <FieldError id={describedBy}>{problem}</FieldError>
        )}
      </div>
    </SettingsRow>
  )
}
