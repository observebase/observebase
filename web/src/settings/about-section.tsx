import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { instanceQuery } from "@/api/instance"
import { useServerOffers } from "@/api/me"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"

import {
  EnvChip,
  SettingsCard,
  SettingsProblem,
  SettingsRow,
} from "./settings-card"
import { SettingsSection } from "./settings-section"

function Pending() {
  return <Skeleton className="h-4 w-32" />
}

export function AboutSection() {
  return (
    <SettingsSection title="About this server">
      <ThisServerCard />
    </SettingsSection>
  )
}

function ThisServerCard() {
  const query = useQuery(instanceQuery())
  const offersMcp = useServerOffers().mcp_server

  if (query.isError && query.data === undefined) {
    return (
      <SettingsCard title="This server">
        <SettingsProblem
          title={couldNotLoad("the server settings")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </SettingsCard>
    )
  }

  const instance = query.data
  return (
    <SettingsCard title="This server">
      <SettingsRow
        label="Public URL"
        mono
        copy={instance?.public_url ?? null}
        note={<EnvChip name="OBSERVEBASE_PUBLIC_URL" />}
      >
        {instance ? instance.public_url : <Pending />}
      </SettingsRow>
      {offersMcp ? (
        <SettingsRow label="MCP URL" mono copy={instance?.mcp_url ?? null}>
          {instance ? instance.mcp_url : <Pending />}
        </SettingsRow>
      ) : null}
      <SettingsRow label="Version" mono>
        {instance ? instance.version : <Pending />}
      </SettingsRow>
    </SettingsCard>
  )
}
