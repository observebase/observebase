import { useContext, useMemo, useRef, useState } from "react"
import { PinIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"

import type { EvidenceItem } from "./claims-model"
import { RunEvidenceContext, useChatPins } from "./evidence-context"
import { evidenceDataPanel } from "./evidence-rail-model"
import { PinTargetLink } from "./pin-lines"
import { latestPin, leadEvidence, pinnedLabel } from "./pin-model"
import { PinPanel } from "./pin-panels"

export function PinEvidence({
  requestId,
  items,
}: {
  requestId: string
  items: readonly EvidenceItem[]
}) {
  const run = useContext(RunEvidenceContext)
  const chat = useChatPins()
  const trigger = useRef<HTMLButtonElement>(null)
  const [pinning, setPinning] = useState<EvidenceItem | null>(null)
  const finding = run?.requestId === requestId ? run.finding : null
  const pinnable = useMemo(
    () =>
      run === null
        ? []
        : items.filter((item) => evidenceDataPanel(run.panels, item.id)),
    [run, items]
  )
  if (chat === null || !chat.canPin || finding === null || run === null) {
    return null
  }
  if (pinnable.length === 0) return null
  const lead = leadEvidence(finding, pinnable)
  const panel =
    pinning === null ? null : evidenceDataPanel(run.panels, pinning.id)
  return (
    <>
      {lead === null ? (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button ref={trigger} type="button" variant="outline" size="sm" />
            }
          >
            <PinIcon aria-hidden="true" />
            Pin evidence
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="min-w-max">
            {pinnable.map((item) => (
              <DropdownMenuItem key={item.id} onClick={() => setPinning(item)}>
                <span className="font-mono text-xs font-medium">
                  {item.label}
                </span>
                {item.title}
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      ) : (
        <Button
          ref={trigger}
          type="button"
          variant="outline"
          size="sm"
          aria-label={`Pin ${lead.label}: ${lead.title}`}
          onClick={() => setPinning(lead)}
        >
          <PinIcon aria-hidden="true" />
          Pin {lead.label}
        </Button>
      )}
      {pinning === null || panel === null ? null : (
        <PinPanel
          where="dashboard"
          panel={panel}
          item={pinning}
          finding={finding}
          requestId={requestId}
          onClose={() => setPinning(null)}
          trigger={trigger}
        />
      )}
    </>
  )
}

export function PinStatus({
  requestId,
  items,
}: {
  requestId: string
  items: readonly EvidenceItem[]
}) {
  const chat = useChatPins()
  const pin = latestPin(chat?.pins ?? [], requestId)
  const label = pin === null ? null : pinnedLabel(pin, items)
  return (
    <p
      role="status"
      className="basis-full text-xs text-muted-foreground empty:hidden"
    >
      {pin === null ? null : (
        <>
          {label} pinned to <PinTargetLink pin={pin} />
        </>
      )}
    </p>
  )
}
