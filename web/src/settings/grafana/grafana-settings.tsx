import { useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { LockIcon, PlusIcon } from "lucide-react"

import { ButtonPager } from "@/components/button-pager"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useButtonPaging } from "@/components/use-button-paging"
import { couldNotLoad } from "@/lib/copy"
import { SettingsCard, SettingsProblem } from "@/settings/settings-card"
import { SettingsSection } from "@/settings/settings-section"
import type { SettingsPanel } from "@/settings/sections"

import { AddConnectionPanel } from "./add-connection-panel"
import { grafanaProblemText } from "./connection-problems"
import { ConnectionsCard } from "./connections-card"
import { EditConnectionPanel } from "./edit-connection-panel"
import { ImportLauncher } from "./import-launcher"
import { ImportProgress } from "./import-progress"
import { connectionsPageQuery, type GrafanaConnection } from "./queries"

type Running = { connectionId: string; syncId: string }

type Props = {
  running: Running | null
  onStarted: (connectionId: string, syncId: string) => void
  panelOpen: boolean
  onPanel: (panel: SettingsPanel | null) => void
}

export function GrafanaSettings({
  running,
  onStarted,
  panelOpen,
  onPanel,
}: Props) {
  const paging = useButtonPaging()
  const query = useQuery(connectionsPageQuery(paging.page, paging.pageSize))
  const [launching, setLaunching] = useState<GrafanaConnection | null>(null)
  const [editingId, setEditingId] = useState<string | null>(null)
  const addButton = useRef<HTMLButtonElement>(null)
  const editTrigger = useRef<HTMLElement | null>(null)
  const editing = query.data?.connections.find((c) => c.id === editingId)

  return (
    <SettingsSection
      title="Grafana connection"
      action={
        <Button
          ref={addButton}
          variant={panelOpen ? "outline" : "default"}
          className="narrow:h-11"
          onClick={() => {
            setEditingId(null)
            onPanel({ kind: "grafana-add" })
          }}
        >
          <PlusIcon aria-hidden="true" />
          Add connection
        </Button>
      }
    >
      <SettingsCard title="Connections">
        {query.isError && query.data === undefined ? (
          <SettingsProblem
            title={couldNotLoad("the Grafana connections")}
            detail={grafanaProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        ) : query.data === undefined ? (
          <div className="border-t p-4">
            <Skeleton className="h-16 w-full" />
          </div>
        ) : query.data.total_count === 0 ? (
          <p className="border-t px-4 py-3 text-13 text-muted-foreground">
            No connections yet.
          </p>
        ) : (
          <ConnectionsCard
            connections={query.data.connections}
            pager={
              <div className="px-4 pb-3">
                <ButtonPager
                  paging={paging}
                  total={query.data.total_count}
                  noun="connections"
                  busy={query.isFetching}
                />
              </div>
            }
            onImport={setLaunching}
            onEdit={(connection, trigger) => {
              editTrigger.current = trigger ?? null
              setEditingId(connection.id)
            }}
          />
        )}
        <p className="flex items-center gap-2 border-t px-4 py-3 text-13 text-muted-foreground">
          <LockIcon aria-hidden="true" className="size-3.5 flex-none" />
          The token is stored encrypted and is never shown again.
        </p>
      </SettingsCard>
      {launching === null ? null : (
        <ImportLauncher
          key={launching.id}
          connection={launching}
          onCancel={() => setLaunching(null)}
          onStarted={(sync) => {
            setLaunching(null)
            onStarted(sync.connection_id, sync.id)
          }}
        />
      )}
      {running === null || launching !== null ? null : (
        <ImportProgress
          key={running.syncId}
          connectionId={running.connectionId}
          syncId={running.syncId}
        />
      )}
      {editing === undefined ? null : (
        <EditConnectionPanel
          key={editing.id}
          connection={editing}
          onClose={() => setEditingId(null)}
          trigger={editTrigger}
        />
      )}
      {panelOpen && editing === undefined ? (
        <AddConnectionPanel onClose={() => onPanel(null)} trigger={addButton} />
      ) : null}
    </SettingsSection>
  )
}
