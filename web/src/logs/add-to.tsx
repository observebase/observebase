import { useRef, useState, type ReactNode, type Ref } from "react"
import { LayoutDashboardIcon, NotebookTextIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { AddToObservationPanel } from "@/observations/add-to-observation-panel"

import { logsPanelFor } from "./add-panel"
import { AddToDashboardPanel } from "./add-to-dashboard-panel"
import { useLogsWorkspace } from "./workspace"

function AddButton({
  buttonRef,
  blocked,
  describedBy,
  onClick,
  children,
}: {
  buttonRef: Ref<HTMLButtonElement>
  blocked: string | undefined
  describedBy: string | undefined
  onClick: () => void
  children: ReactNode
}) {
  return (
    <Button
      ref={buttonRef}
      type="button"
      variant="outline"
      size="sm"
      className="narrow:h-11"
      disabled={blocked !== undefined}
      title={blocked}
      aria-describedby={describedBy}
      onClick={onClick}
    >
      {children}
    </Button>
  )
}

type AddTarget = "dashboard" | "observation"

export function useAddTo() {
  const [target, setTarget] = useState<AddTarget | null>(null)
  const dashboardRef = useRef<HTMLButtonElement>(null)
  const observationRef = useRef<HTMLButtonElement>(null)
  return {
    target,
    setTarget,
    close: () => setTarget(null),
    dashboardRef,
    observationRef,
  }
}

type AddTo = ReturnType<typeof useAddTo>

export function AddToActions({
  adding: { dashboardRef, observationRef },
  blocked,
  describedBy,
  onOpen,
}: {
  adding: AddTo
  blocked: string | undefined
  describedBy: string | undefined
  onOpen: (target: AddTarget) => void
}) {
  return (
    <>
      <AddButton
        buttonRef={dashboardRef}
        blocked={blocked}
        describedBy={describedBy}
        onClick={() => onOpen("dashboard")}
      >
        <LayoutDashboardIcon aria-hidden="true" />
        Add to dashboard
      </AddButton>
      <AddButton
        buttonRef={observationRef}
        blocked={blocked}
        describedBy={describedBy}
        onClick={() => onOpen("observation")}
      >
        <NotebookTextIcon aria-hidden="true" />
        Add to observation
      </AddButton>
    </>
  )
}

export function AddToPanel({
  adding: { target, close, dashboardRef, observationRef },
}: {
  adding: AddTo
}) {
  const { datasource, search, effectiveQuery, range } = useLogsWorkspace()
  if (target === null || effectiveQuery === undefined) return null
  if (target === "dashboard") {
    return (
      <AddToDashboardPanel
        datasource={datasource.uid}
        query={effectiveQuery}
        onClose={close}
        trigger={dashboardRef}
      />
    )
  }
  return (
    <AddToObservationPanel
      panel={logsPanelFor({
        id: "logs",
        title: "Logs",
        datasource: datasource.uid,
        query: effectiveQuery,
        y: 0,
      })}
      from={range.from}
      to={range.to}
      defaultObservationId={search.observation}
      onClose={close}
      trigger={observationRef}
    />
  )
}
