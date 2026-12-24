import { useEffect, type RefObject } from "react"

import { AddPanelToDashboard } from "@/dashboards/add-panel-to-dashboard"
import type { Answer } from "@/answers/queries"
import { AddToObservationPanel } from "@/observations/add-to-observation-panel"
import type { DataPanel } from "@/spec"

import type { EvidenceItem } from "./claims-model"
import { useChatPins } from "./evidence-context"
import { slotPanel } from "./evidence-rail-model"
import { useAddedTarget } from "./pin-capture"
import { usePinEvidence } from "./pin-queries"
import { useRailStore } from "./rail-store"

export type PinWhere = "dashboard" | "observation"

export function PinPanel({
  where,
  panel,
  item,
  finding,
  requestId,
  onClose,
  trigger,
}: {
  where: PinWhere
  panel: DataPanel
  item: EvidenceItem
  finding: Answer
  requestId: string
  onClose: () => void
  trigger: RefObject<HTMLElement | null>
}) {
  const chat = useChatPins()
  const pin = usePinEvidence(chat?.chatId ?? "")
  const hold = useRailStore((state) => state.hold)
  const release = useRailStore((state) => state.release)

  useEffect(() => {
    hold()
    return release
  }, [hold, release])

  useAddedTarget(chat?.canPin === true, (target) => {
    pin.mutate({ requestId, evidenceId: item.id, target })
  })

  return where === "dashboard" ? (
    <AddPanelToDashboard
      idBase="evidence"
      defaultTitle={item.title}
      summary="Add a panel from the evidence of an answer"
      panelFor={(slot) => slotPanel(panel, slot)}
      onClose={onClose}
      trigger={trigger}
    />
  ) : (
    <AddToObservationPanel
      panel={slotPanel(panel, { id: "evidence", y: 0, title: item.title })}
      from={item.from}
      to={item.to}
      defaultObservationId={finding.observation_id ?? undefined}
      onClose={onClose}
      trigger={trigger}
    />
  )
}
