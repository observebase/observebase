import {
  LockableSwitchRow,
  SwitchCard,
  SwitchRow,
  useSettingSwitch,
} from "@/settings/setting-switch"
import { EnvChip } from "@/settings/settings-card"
import type { SettingEntry } from "@/settings/workspace-settings"

function builtinChip(entry: SettingEntry | undefined) {
  if (
    entry === undefined ||
    entry.source !== "environment" ||
    entry.environment === null
  ) {
    return null
  }
  const name = `${entry.environment}=${entry.value}`
  return entry.value === "on" ? (
    <EnvChip lead="Allowed by" name={name} />
  ) : (
    <EnvChip lead="Turned off by" name={name} />
  )
}

export function BuiltinAgentCard() {
  const state = useSettingSwitch("builtin_agent")
  const chip = builtinChip(state.entry)
  return (
    <SwitchCard title="Built-in agent">
      <SwitchRow label="Observer and custom agents" state={state} />
      {chip === null ? null : (
        <div className="flex flex-wrap items-center gap-2 border-t px-4 py-3.5">
          {chip}
        </div>
      )}
    </SwitchCard>
  )
}

export function PrivateChatCard() {
  return (
    <SwitchCard title="Who may answer a private chat">
      <LockableSwitchRow
        label="Connected agents"
        setting="private_chat_connected_agents"
      />
      <LockableSwitchRow
        label="Service accounts that take runs"
        setting="private_chat_service_accounts"
      />
      <LockableSwitchRow label="A2A agents" setting="private_chat_a2a_agents" />
    </SwitchCard>
  )
}
