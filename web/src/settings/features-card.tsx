import { LockableSwitchRow, SwitchCard } from "./setting-switch"

export function FeaturesCard() {
  return (
    <SwitchCard title="Features">
      <LockableSwitchRow label="Public links" setting="public_links" />
      <LockableSwitchRow label="MCP server" setting="mcp_server" />
      <LockableSwitchRow label="Webhooks" setting="webhooks" />
      <LockableSwitchRow label="MCP sources" setting="mcp_sources" />
    </SwitchCard>
  )
}
