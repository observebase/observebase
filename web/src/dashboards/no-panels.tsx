import { PlusIcon } from "lucide-react"

import { EmptyState } from "@/components/empty-state"
import { Button } from "@/components/ui/button"
import { useDisabledReason } from "@/components/ui/disabled-reason"
import { NoDatasource } from "@/datasources/no-datasource"
import { useNoAddedDatasource } from "@/home/no-datasources"

type Props = {
  mayEdit: boolean
  onAddPanel: (() => void) | null
  blockedBy: string | null
}

function sentence(reason: string): string {
  return `${reason.charAt(0).toUpperCase()}${reason.slice(1)}.`
}

export function NoPanels({ mayEdit, onAddPanel, blockedBy }: Props) {
  const noDatasource = useNoAddedDatasource()
  const { props, hint } = useDisabledReason(
    blockedBy === null ? null : sentence(blockedBy)
  )
  if (!mayEdit) {
    return (
      <EmptyState title="No panels yet">
        Nobody has added a panel to this dashboard yet.
      </EmptyState>
    )
  }
  if (noDatasource) {
    return (
      <NoDatasource title="No panels yet">
        A panel reads from a datasource, and none has been added yet.
      </NoDatasource>
    )
  }
  if (onAddPanel === null) return <EmptyState title="No panels yet" />
  return (
    <EmptyState
      title="No panels yet"
      action={
        <div className="flex flex-col items-center gap-1.5">
          <Button disabled={blockedBy !== null} onClick={onAddPanel} {...props}>
            <PlusIcon aria-hidden="true" />
            Add panel
          </Button>
          {hint}
        </div>
      }
    >
      Add a panel and write its query to start this dashboard.
    </EmptyState>
  )
}
