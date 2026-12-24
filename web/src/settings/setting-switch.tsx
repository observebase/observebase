import type { ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { Switch } from "@/components/ui/switch"
import { couldNotLoad } from "@/lib/copy"
import {
  EnvChip,
  SettingsCard,
  SettingsProblem,
} from "@/settings/settings-card"
import {
  useSaveWorkspaceSettings,
  workspaceSettingsProblems,
  workspaceSettingsQuery,
  type SettingEntry,
  type WorkspaceSettings,
} from "@/settings/workspace-settings"

type SwitchKey = Extract<
  SettingEntry["key"],
  | "builtin_agent"
  | "private_chat_connected_agents"
  | "private_chat_service_accounts"
  | "private_chat_a2a_agents"
  | "public_links"
  | "mcp_server"
  | "webhooks"
  | "mcp_sources"
>

type SwitchState = {
  entry: SettingEntry | undefined
  on: boolean
  locked: boolean
  set: (on: boolean) => void
}

function withValue(
  settings: WorkspaceSettings | undefined,
  key: SwitchKey,
  value: SettingEntry["value"]
): WorkspaceSettings | undefined {
  if (settings === undefined) return undefined
  return {
    ...settings,
    settings: settings.settings.map((entry) =>
      entry.key === key ? { ...entry, value } : entry
    ),
  }
}

export function useSettingSwitch(key: SwitchKey): SwitchState {
  const settings = useQuery(workspaceSettingsQuery())
  const save = useSaveWorkspaceSettings()
  const queryClient = useQueryClient()
  const entry = settings.data?.settings.find((one) => one.key === key)
  return {
    entry,
    on: entry?.value === "on",
    locked: entry?.source === "environment",
    set: (on) => {
      const queryKey = workspaceSettingsQuery().queryKey
      const previous = queryClient
        .getQueryData(queryKey)
        ?.settings.find((one) => one.key === key)?.value
      const value = on ? "on" : "off"
      void queryClient.cancelQueries({ queryKey })
      queryClient.setQueryData(queryKey, (current) =>
        withValue(current, key, value)
      )
      save
        .mutateAsync({ name: null, settings: { [key]: value } })
        .catch((error: unknown) => {
          if (previous !== undefined) {
            queryClient.setQueryData(queryKey, (current) =>
              withValue(current, key, previous)
            )
          }
          toast.error(problemText(error, workspaceSettingsProblems))
        })
    },
  }
}

export function SwitchCard({
  title,
  children,
}: {
  title: string
  children: ReactNode
}) {
  const settings = useQuery(workspaceSettingsQuery())
  return (
    <SettingsCard title={title}>
      {settings.isError && settings.data === undefined ? (
        <SettingsProblem
          title={couldNotLoad("settings")}
          detail={loadProblemText(settings.error)}
          retrying={settings.isFetching}
          onRetry={() => void settings.refetch()}
        />
      ) : (
        children
      )}
    </SettingsCard>
  )
}

export function SwitchRow({
  label,
  state,
  note,
}: {
  label: string
  state: SwitchState
  note?: ReactNode
}) {
  return (
    <div className="flex min-h-11 items-center gap-4 border-t px-4 py-3.5">
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
        <span className="text-sm font-medium">{label}</span>
        {note}
      </div>
      <Switch
        checked={state.on}
        disabled={state.entry === undefined || state.locked}
        aria-label={label}
        onCheckedChange={state.set}
      />
    </div>
  )
}

function EnvironmentNote({ state }: { state: SwitchState }) {
  const { entry } = state
  if (!state.locked || entry === undefined || entry.environment === null) {
    return null
  }
  return <EnvChip name={`${entry.environment}=${entry.value}`} />
}

export function LockableSwitchRow({
  label,
  setting,
}: {
  label: string
  setting: SwitchKey
}) {
  const state = useSettingSwitch(setting)
  return (
    <SwitchRow
      label={label}
      state={state}
      note={<EnvironmentNote state={state} />}
    />
  )
}
