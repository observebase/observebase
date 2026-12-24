import type { ReactElement } from "react"
import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { instanceQuery } from "@/api/instance"
import { RelativeTime } from "@/components/relative-time"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { ButtonPager } from "@/components/button-pager"
import { Skeleton } from "@/components/ui/skeleton"
import {
  useButtonPaging,
  type ButtonPaging,
} from "@/components/use-button-paging"
import { couldNotLoad } from "@/lib/copy"
import { CodeSnippet } from "@/service-accounts/code-snippet"
import {
  SettingsCard,
  SettingsProblem,
  SettingsRow,
} from "@/settings/settings-card"
import { SettingsSection } from "@/settings/settings-section"

import { DisconnectButton } from "./disconnect-button"
import { ModeSelect } from "./mode-select"
import { useAllGrants, useMyGrants } from "./queries"
import {
  agentName,
  connectPrompt,
  modeLabel,
  type ConnectedAgent,
  type GrantScope,
} from "./rows"
import { claudeOAuthSnippet } from "./snippets"

function grantId(grant: ConnectedAgent): string {
  return grant.id
}

export function ConnectedAgentsSection() {
  return (
    <SettingsSection title="Connected agents">
      <MyAgentsCards />
    </SettingsSection>
  )
}

function ConnectSnippet() {
  const instance = useQuery(instanceQuery())
  if (instance.data === undefined) return null
  return (
    <CodeSnippet
      code={claudeOAuthSnippet(instance.data.mcp_url)}
      label="Claude Code connect command"
    />
  )
}

function MyAgentsCards() {
  const paging = useButtonPaging()
  const query = useMyGrants(paging.page, paging.pageSize)
  const title = "Your connected agents"
  if (query.isError && query.data === undefined) {
    return (
      <SettingsCard title={title}>
        <SettingsProblem
          title={couldNotLoad("connected agents")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </SettingsCard>
    )
  }
  const grants = query.data?.grants
  if (query.data === undefined || grants === undefined) {
    return (
      <SettingsCard title={title}>
        <SettingsRow label="Agents">
          <Skeleton className="h-4 w-32" />
        </SettingsRow>
      </SettingsCard>
    )
  }
  const prompt = connectPrompt(query.data.total_count)
  return (
    <>
      <SettingsCard title={title}>
        {prompt === "none" ? (
          <p className="border-t px-4 py-3 text-13 text-muted-foreground">
            No agents connected.
          </p>
        ) : (
          <GrantsTable
            grants={grants}
            scope="mine"
            label={title}
            pager={<GrantsPager paging={paging} query={query} />}
          />
        )}
      </SettingsCard>
      <SettingsCard
        title={prompt === "another" ? "Connect another" : "Connect an agent"}
      >
        <div className="border-t p-4">
          <ConnectSnippet />
        </div>
      </SettingsCard>
    </>
  )
}

export function EveryonesAgentsCard() {
  const paging = useButtonPaging()
  const query = useAllGrants(paging.page, paging.pageSize)
  const title = "Everyone's connected agents"
  if (query.isError && query.data === undefined) {
    return (
      <SettingsCard title={title}>
        <SettingsProblem
          title={couldNotLoad("everyone's connected agents")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </SettingsCard>
    )
  }
  const grants = query.data?.grants
  return (
    <SettingsCard title={title}>
      {query.data === undefined || grants === undefined ? (
        <SettingsRow label="Agents">
          <Skeleton className="h-4 w-32" />
        </SettingsRow>
      ) : query.data.total_count === 0 ? (
        <p className="border-t px-4 py-3 text-13 text-muted-foreground">
          No agents connected.
        </p>
      ) : (
        <GrantsTable
          grants={grants}
          scope="all"
          label={title}
          pager={<GrantsPager paging={paging} query={query} />}
        />
      )}
    </SettingsCard>
  )
}

function GrantsPager({
  paging,
  query,
}: {
  paging: ButtonPaging
  query: Pick<ReturnType<typeof useMyGrants>, "data" | "isFetching">
}) {
  if (query.data === undefined) return null
  return (
    <div className="px-4 pb-3">
      <ButtonPager
        paging={paging}
        total={query.data.total_count}
        noun="agents"
        busy={query.isFetching}
      />
    </div>
  )
}

function grantColumns(scope: GrantScope): DataGridColumn<ConnectedAgent>[] {
  return [
    {
      id: "agent",
      header: "Agent",
      minWidth: 180,
      flex: 1.5,
      autoHeight: true,
      cell: (grant) => (
        <div className="py-2">
          <div className="font-medium wrap-anywhere">
            {agentName(grant.client.name)}
          </div>
          <div className="text-xs wrap-anywhere text-muted-foreground">
            {grant.client.redirect_host}
          </div>
        </div>
      ),
    },
    ...(scope === "all"
      ? [
          {
            id: "person",
            header: "User",
            minWidth: 200,
            flex: 1.5,
            autoHeight: true,
            cell: (grant: ConnectedAgent) => (
              <span className="py-2 wrap-anywhere text-muted-foreground">
                {`${grant.user.name} (${grant.user.email})`}
              </span>
            ),
          },
        ]
      : []),
    {
      id: "mode",
      header: "Mode",
      minWidth: 150,
      cell: (grant) =>
        scope === "mine" ? (
          <ModeSelect
            grantId={grant.id}
            mode={grant.mode}
            name={agentName(grant.client.name)}
          />
        ) : (
          <span className="text-muted-foreground">{modeLabel(grant.mode)}</span>
        ),
    },
    {
      id: "connected",
      header: "Connected",
      minWidth: 150,
      cell: (grant) => (
        <span className="text-muted-foreground">
          Connected <RelativeTime iso={grant.created_at} />
        </span>
      ),
    },
    {
      id: "lastUsed",
      header: "Last used",
      minWidth: 150,
      cell: (grant) => (
        <span className="text-muted-foreground">
          {grant.last_used_at === null ? (
            "Not used yet"
          ) : (
            <>
              Last used <RelativeTime iso={grant.last_used_at} />
            </>
          )}
        </span>
      ),
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: 140,
      cell: (grant) => <DisconnectButton grant={grant} scope={scope} />,
    },
  ]
}

function GrantsTable({
  grants,
  scope,
  label,
  pager,
}: {
  grants: readonly ConnectedAgent[]
  scope: GrantScope
  label: string
  pager: ReactElement
}) {
  return (
    <DataGrid
      label={label}
      rows={grants}
      columns={grantColumns(scope)}
      rowId={grantId}
      bare
      className="border-t"
      pager={pager}
    />
  )
}
