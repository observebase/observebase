import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { upperFirst } from "@/lib/text"

import { SettingsCard, SettingsProblem, SettingsRow } from "./settings-card"
import { SettingsSection } from "./settings-section"
import { workspaceSettingsQuery, type SettingEntry } from "./workspace-settings"

const sourceText: Record<SettingEntry["source"], string> = {
  environment: "Set by the server",
  workspace: "Set in this workspace",
  default: "Default",
}

export function SettingsOverview() {
  const query = useQuery(workspaceSettingsQuery())
  const workspace = query.data
  return (
    <SettingsSection title="General">
      <SettingsCard title="Workspace settings">
        {workspace !== undefined ? (
          <>
            <SettingsRow label="Name">{workspace.name}</SettingsRow>
            {workspace.settings.map((entry) => (
              <SettingsRow
                key={entry.key}
                label={upperFirst(entry.key.replaceAll("_", " "))}
                note={
                  <span className="text-xs text-muted-foreground">
                    {sourceText[entry.source]}
                  </span>
                }
              >
                {entry.value === "" ? "Not set" : entry.value}
              </SettingsRow>
            ))}
          </>
        ) : query.isError ? (
          <SettingsProblem
            title={couldNotLoad("the workspace settings")}
            detail={loadProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        ) : (
          <SettingsRow label="Loading">
            <Skeleton className="h-4 w-32" />
          </SettingsRow>
        )}
      </SettingsCard>
    </SettingsSection>
  )
}
