import { useRef, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import {
  LoaderCircleIcon,
  LockIcon,
  PlusIcon,
  RefreshCwIcon,
} from "lucide-react"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
import { useServerOffers } from "@/api/me"
import { Alert, AlertDescription } from "@/components/ui/alert"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { EmptyState } from "@/components/empty-state"
import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { EveryonesAgentsCard } from "@/connected-agents/connected-agents-card"
import { providerGroups } from "@/conversation/model-choice"
import { couldNotLoad, noModelText } from "@/lib/copy"
import { modelCatalogueQuery, useAgentInfo } from "@/observebase/queries"
import { ApiKeysCard } from "@/settings/api-keys-card"
import { dailySpendText, effortName, providerName } from "@/settings/format"
import {
  EnvChip,
  SettingsCard,
  SettingsProblem,
  SettingsRow,
} from "@/settings/settings-card"
import { SettingsSection } from "@/settings/settings-section"
import type { SettingsPanel } from "@/settings/sections"
import { WorkspaceSettingsForm } from "@/settings/workspace-section"

import { BuiltinAgentCard, PrivateChatCard } from "./agent-switches"
import { FetchedModels } from "./fetched-models"
import { ProviderPanel } from "./provider-panel"
import { kindLabel, providerProblemText } from "./provider-problems"
import {
  modelProvidersQuery,
  useDeleteProvider,
  useRefreshModelLists,
  useSetDefaultModel,
  type ModelProvider,
  type ModelProviderList,
} from "./queries"

type Props = {
  panelOpen: boolean
  onPanel: (panel: SettingsPanel | null) => void
}

export function ModelsSettings(props: Props) {
  const builtinAgent = useServerOffers().builtin_agent
  return builtinAgent ? <AgentsAndModels {...props} /> : <AgentsOnly />
}

function AgentsOfEveryone() {
  return useServerOffers().mcp_server ? <EveryonesAgentsCard /> : null
}

function AgentsOnly() {
  return (
    <SettingsSection title="Agents">
      <BuiltinAgentCard />
      <PrivateChatCard />
      <WorkspaceSettingsForm part="runs" />
      <AgentsOfEveryone />
      <ApiKeysCard />
    </SettingsSection>
  )
}

function AgentsAndModels({ panelOpen, onPanel }: Props) {
  const query = useQuery(modelProvidersQuery())
  const [editingId, setEditingId] = useState<string | null>(null)
  const addButton = useRef<HTMLButtonElement>(null)
  const editTrigger = useRef<HTMLElement | null>(null)
  const editing = query.data?.providers.find((one) => one.id === editingId)
  const listed = query.data !== undefined && !connectsNothing(query.data)
  const secretKeySet = query.data?.secret_key_set !== false
  const add = (
    <Button
      ref={addButton}
      variant="outline"
      size="sm"
      className="narrow:h-11"
      onClick={() => {
        setEditingId(null)
        onPanel({ kind: "model-provider-add" })
      }}
    >
      <PlusIcon aria-hidden="true" />
      Add a provider
    </Button>
  )

  return (
    <SettingsSection title="Agents and models">
      <BuiltinAgentCard />
      <PrivateChatCard />
      <SettingsCard
        title="Model providers"
        {...(query.data === undefined
          ? {}
          : { hint: providerCountText(query.data) })}
        {...(listed
          ? {
              action: (
                <div className="flex flex-wrap gap-2">
                  <RefreshButton />
                  {add}
                </div>
              ),
            }
          : {})}
      >
        <ProviderList
          add={add}
          onEdit={(provider, trigger) => {
            editTrigger.current = trigger
            setEditingId(provider.id)
          }}
        />
      </SettingsCard>
      <WorkspaceSettingsForm part="agents" />
      <AgentsOfEveryone />
      <ApiKeysCard />
      {editing === undefined ? null : (
        <ProviderPanel
          key={editing.id}
          provider={editing}
          secretKeySet={secretKeySet}
          onClose={() => setEditingId(null)}
          trigger={editTrigger}
        />
      )}
      {panelOpen && editing === undefined ? (
        <ProviderPanel
          secretKeySet={secretKeySet}
          onClose={() => onPanel(null)}
          trigger={addButton}
        />
      ) : null}
    </SettingsSection>
  )
}

function ProviderList({
  add,
  onEdit,
}: {
  add: ReactNode
  onEdit: (provider: ModelProvider, trigger: HTMLElement | null) => void
}) {
  const query = useQuery(modelProvidersQuery())
  if (query.data === undefined) {
    return query.isError ? (
      <SettingsProblem
        title={couldNotLoad("the model providers")}
        detail={providerProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : (
      <div className="border-t p-4">
        <Skeleton className="h-16 w-full" />
      </div>
    )
  }
  const runtimeProblem = query.data.agent_runtime ? null : <RuntimeProblem />
  if (connectsNothing(query.data)) {
    return (
      <div className="border-t">
        {runtimeProblem}
        <EmptyState
          title={`${noModelText}.`}
          docs="operate/models-and-providers"
          action={add}
        >
          Add a provider to connect one. The built-in agent can answer as soon
          as you do.
        </EmptyState>
      </div>
    )
  }
  return (
    <>
      {runtimeProblem}
      <AgentRows defaultModel={query.data.default_model} />
      {query.data.environment === null ? null : (
        <ServerProvider environment={query.data.environment} />
      )}
      <AddedProviders providers={query.data.providers} onEdit={onEdit} />
    </>
  )
}

function connectsNothing(list: ModelProviderList): boolean {
  return list.environment === null && list.providers.length === 0
}

function providerCountText(list: ModelProviderList): string {
  const providers = list.providers.length + (list.environment === null ? 0 : 1)
  const models =
    (list.environment?.models.length ?? 0) +
    list.providers.reduce(
      (total, provider) =>
        total +
        new Set([
          ...provider.models,
          ...provider.model_list.models
            .filter((model) => !model.hidden)
            .map((model) => model.id),
        ]).size,
      0
    )
  return `${providers} ${providers === 1 ? "provider" : "providers"}, ${models} ${models === 1 ? "model" : "models"}`
}

function RefreshButton() {
  const refresh = useRefreshModelLists()
  return (
    <Button
      variant="outline"
      size="sm"
      className="narrow:h-11"
      disabled={refresh.isPending}
      focusableWhenDisabled
      aria-busy={refresh.isPending}
      onClick={() =>
        refresh.mutate(undefined, {
          onSuccess: (lists) => {
            const all = [
              ...(lists.environment === null ? [] : [lists.environment]),
              ...lists.providers,
            ]
            const failed = all.filter(
              (provider) => provider.model_list.error !== null
            ).length
            if (failed === 0) {
              toast.success("Model lists refreshed")
            } else {
              toast.error(
                `${failed} of ${all.length} model ${all.length === 1 ? "list" : "lists"} could not be refreshed`
              )
            }
          },
          onError: (error) => toast.error(providerProblemText(error)),
        })
      }
    >
      {refresh.isPending ? (
        <LoaderCircleIcon
          aria-hidden="true"
          className="motion-safe:animate-spin"
        />
      ) : (
        <RefreshCwIcon aria-hidden="true" />
      )}
      Refresh models
    </Button>
  )
}

function ServerProvider({
  environment,
}: {
  environment: NonNullable<ModelProviderList["environment"]>
}) {
  return (
    <>
      <SettingsRow
        label="Provider"
        note={<EnvChip name="OBSERVEBASE_LLM_PROVIDER" />}
      >
        {providerName(environment.provider)}
      </SettingsRow>
      <SettingsRow
        label="Base URL"
        mono
        note={<EnvChip name="OBSERVEBASE_LLM_BASE_URL" />}
      >
        {environment.host ?? "The provider's own address"}
      </SettingsRow>
      <SettingsRow
        label="Models"
        mono
        note={<EnvChip name="OBSERVEBASE_LLM_MODELS" />}
      >
        {environment.typed_models.join(", ")}
      </SettingsRow>
      <SettingsRow label="Fetched models" block>
        <FetchedModels
          target="environment"
          list={environment.model_list}
          typed={environment.typed_models}
        />
      </SettingsRow>
    </>
  )
}

function AgentRows({ defaultModel }: { defaultModel: string | null }) {
  const query = useAgentInfo()
  const agent = query.data
  if (query.isError && agent === undefined) {
    return (
      <SettingsProblem
        title={couldNotLoad("the agent settings")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  const spend = agent === undefined ? null : dailySpendText(agent)
  return (
    <>
      <DefaultModelRow chosen={defaultModel} />
      <SettingsRow label="Effort">
        {agent === undefined ? (
          <Skeleton className="h-4 w-16" />
        ) : agent.available ? (
          effortName(agent.effort)
        ) : (
          "Not set"
        )}
      </SettingsRow>
      {spend === null ? null : (
        <SettingsRow label="Spent today">{spend}</SettingsRow>
      )}
    </>
  )
}

const automatic = "automatic"

function DefaultModelRow({ chosen }: { chosen: string | null }) {
  const catalogue = useQuery(modelCatalogueQuery())
  const choose = useSetDefaultModel()
  if (catalogue.data === undefined) {
    return catalogue.isError ? (
      <SettingsProblem
        title={couldNotLoad("the models")}
        detail={loadProblemText(catalogue.error)}
        retrying={catalogue.isFetching}
        onRetry={() => void catalogue.refetch()}
      />
    ) : (
      <SettingsRow label="Default model">
        <Skeleton className="h-4 w-32" />
      </SettingsRow>
    )
  }
  const groups = providerGroups(catalogue.data.models)
  if (groups.length === 0) return null
  const shown = choose.isPending ? choose.variables : chosen
  return (
    <SettingsRow label="Default model">
      <Select
        items={[
          { value: automatic, label: "Automatic" },
          ...groups.flatMap((group) =>
            group.models.map((entry) => ({
              value: entry.id,
              label: `${group.label} - ${entry.label}`,
            }))
          ),
        ]}
        value={shown ?? automatic}
        onValueChange={(pick) => {
          if (pick === null) return
          const model = pick === automatic ? null : pick
          if (model === shown) return
          choose.mutate(model, {
            onError: (error) => toast.error(providerProblemText(error)),
          })
        }}
      >
        <SelectTrigger
          aria-label="Default model"
          className="w-full max-w-80 narrow:h-11"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent alignItemWithTrigger={false} align="start">
          <SelectItem value={automatic}>Automatic</SelectItem>
          {groups.map((group) => (
            <SelectGroup key={group.provider}>
              <SelectLabel>{group.label}</SelectLabel>
              {group.models.map((entry) => (
                <SelectItem key={entry.id} value={entry.id}>
                  {entry.label}
                </SelectItem>
              ))}
            </SelectGroup>
          ))}
        </SelectContent>
      </Select>
    </SettingsRow>
  )
}

function AddedProviders({
  providers,
  onEdit,
}: {
  providers: ModelProvider[]
  onEdit: (provider: ModelProvider, trigger: HTMLElement | null) => void
}) {
  const remove = useDeleteProvider()
  const [removing, setRemoving] = useState<ModelProvider | null>(null)
  const buttons = useRef(new Map<string, HTMLButtonElement>())

  function changeOpen(open: boolean) {
    if (open || remove.isPending) return
    setRemoving(null)
    remove.reset()
  }

  function confirm() {
    if (removing === null) return
    const label = removing.label
    remove.mutateAsync(removing.id).then(
      () => {
        setRemoving(null)
        toast.success(`Removed ${label}`)
      },
      () => {}
    )
  }

  return (
    <>
      {providers.length === 0 ? null : (
        <ul className="divide-y border-t">
          {providers.map((provider) => (
            <li
              key={provider.id}
              className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 px-4 py-3"
            >
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-13 font-medium wrap-anywhere">
                  {provider.label}
                </span>
                <span className="text-xs text-muted-foreground">
                  {kindLabel(provider.kind)}
                  {provider.base_url === null ? "" : ` · ${provider.base_url}`}
                </span>
                {provider.models.length === 0 ? null : (
                  <span className="font-mono text-xs wrap-anywhere">
                    {provider.models.join(", ")}
                  </span>
                )}
                <span className="flex items-center gap-1 text-xs text-muted-foreground">
                  <LockIcon aria-hidden="true" className="size-3 flex-none" />
                  {provider.key_set ? "Key stored" : "No key"}
                </span>
                {provider.provisioned ? (
                  <span className="text-xs text-muted-foreground">
                    Set by the model providers file
                  </span>
                ) : null}
              </div>
              <div className="flex gap-2">
                <Button
                  ref={(button) => {
                    if (button === null) buttons.current.delete(provider.id)
                    else buttons.current.set(provider.id, button)
                  }}
                  variant="outline"
                  size="sm"
                  className="narrow:h-11"
                  disabled={provider.provisioned}
                  aria-label={`Edit ${provider.label}`}
                  onClick={() =>
                    onEdit(provider, buttons.current.get(provider.id) ?? null)
                  }
                >
                  Edit
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  className="narrow:h-11"
                  disabled={provider.provisioned}
                  aria-label={`Remove ${provider.label}`}
                  onClick={() => setRemoving(provider)}
                >
                  Remove
                </Button>
              </div>
              <div className="w-full">
                <FetchedModels
                  target={provider.id}
                  list={provider.model_list}
                  typed={provider.models}
                />
              </div>
            </li>
          ))}
        </ul>
      )}
      <AlertDialog open={removing !== null} onOpenChange={changeOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">
              Remove {removing?.label}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              The stored key is deleted, and so is its host on the Outbound
              access list unless something else uses it. A custom agent, a
              queued run or a queued chat turn that names one of its models
              stops the removal: change those first. Finished runs keep showing
              the model they ran on.
            </AlertDialogDescription>
          </AlertDialogHeader>
          {remove.isError ? (
            <Alert variant="destructive">
              <AlertDescription>
                {providerProblemText(remove.error)}
              </AlertDescription>
            </Alert>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel aria-disabled={remove.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={remove.isPending}
              focusableWhenDisabled
              aria-busy={remove.isPending}
              onClick={confirm}
            >
              {remove.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              Remove provider
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

function RuntimeProblem() {
  return (
    <p role="alert" className="border-t px-4 py-3 text-xs text-destructive">
      The agent runtime did not start on this server, so no model can run. The
      server log says why.
    </p>
  )
}
