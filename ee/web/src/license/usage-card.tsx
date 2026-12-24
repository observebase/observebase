import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import {
  SettingsCard,
  SettingsProblem,
  SettingsRow,
} from "@/settings/settings-card"

import { licenseUsageQuery } from "./queries"
import { ReviewUsers } from "./review-users"

const count = (n: number) => n.toLocaleString("en-US")

export function UsageCard({ limit }: { limit: number | undefined }) {
  const query = useQuery(licenseUsageQuery())
  const usage = query.data
  return (
    <SettingsCard
      title="Accounts in use"
      hint="Everyone who is not deactivated, counted once. Service accounts and agents do not count."
      action={<ReviewUsers />}
    >
      {usage !== undefined ? (
        <>
          <SettingsRow label="In use">
            {limit === undefined
              ? count(usage.accounts_in_use)
              : `${count(usage.accounts_in_use)} of ${count(limit)}`}
          </SettingsRow>
          <SettingsRow label="No sign-in for 90 days">
            {count(usage.idle)}
          </SettingsRow>
          <SettingsRow label="In no workspace">
            {count(usage.without_workspace)}
          </SettingsRow>
          {usage.workspaces.length > 1
            ? usage.workspaces.map((workspace) => (
                <SettingsRow
                  key={workspace.slug}
                  label={`In ${workspace.name}`}
                >
                  {count(workspace.accounts)}
                </SettingsRow>
              ))
            : null}
        </>
      ) : query.isError ? (
        <SettingsProblem
          title={couldNotLoad("the accounts in use")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      ) : (
        <div className="p-4">
          <Skeleton className="h-4 w-32" />
        </div>
      )}
    </SettingsCard>
  )
}
