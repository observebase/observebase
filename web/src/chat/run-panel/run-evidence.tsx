import { useEffect, useMemo, useState } from "react"

import { EvidencePanel } from "@/answers/evidence-panel"
import { evidencePanels, type Answer } from "@/answers/queries"
import { evidenceNumeral } from "@/conversation/thread-answer-model"
import {
  datasourceNames,
  panelDatasource,
  type EvidenceItem,
} from "@/runs/claims-model"
import { evidenceDataPanel } from "@/runs/evidence-model"
import type { Panel } from "@/spec"

import { EvidenceMenu } from "./evidence-menu"
import { evidenceElementId, type EvidenceRow } from "./run-trace-model"
import { useDatasourceNames } from "./use-datasource-names"

const evidenceHeight = 200

function EvidenceChart({
  finding,
  item,
  panels,
  highlighted,
  open,
  onToggle,
}: {
  finding: Answer
  item: EvidenceItem
  panels: readonly Panel[]
  highlighted: boolean
  open: boolean
  onToggle: () => void
}) {
  const panel = panels.find((each) => each.id === item.id)
  const names = datasourceNames(finding, useDatasourceNames())
  if (panel === undefined) {
    return <p className="text-13 wrap-anywhere">{item.title}</p>
  }
  const dataPanel = evidenceDataPanel(panels, item.id)
  const uid = panelDatasource(panel)
  return (
    <EvidencePanel
      answerId={finding.id}
      panel={panel}
      from={item.from}
      to={item.to}
      height={evidenceHeight}
      numeral={evidenceNumeral(item.label)}
      source={uid === null ? undefined : (names.get(uid) ?? uid)}
      highlighted={highlighted}
      fold={{ open, onToggle }}
      actions={
        dataPanel === null ? null : (
          <EvidenceMenu
            item={item}
            panel={dataPanel}
            observationId={finding.observation_id}
          />
        )
      }
    />
  )
}

export function RunEvidence({
  ownerId,
  finding,
  rows,
  highlighted,
  reveal,
  onShowStep,
  onRevealed,
}: {
  ownerId: string
  finding: Answer | null
  rows: readonly EvidenceRow[]
  highlighted: string | null
  reveal: string | null
  onShowStep?: (index: number) => void
  onRevealed: () => void
}) {
  const panels = useMemo(
    () => (finding === null ? [] : evidencePanels(finding)),
    [finding]
  )
  const [folded, setFolded] = useState<readonly string[]>([])
  const revealed = reveal !== null && folded.includes(reveal)
  if (revealed) setFolded(folded.filter((id) => id !== reveal))

  useEffect(() => {
    if (reveal === null) return
    document
      .getElementById(evidenceElementId(ownerId, reveal))
      ?.scrollIntoView({ block: "nearest" })
    onRevealed()
  }, [reveal, ownerId, onRevealed])

  if (finding === null || rows.length === 0) {
    return (
      <p className="text-13 text-muted-foreground">
        This answer has no evidence.
      </p>
    )
  }
  const toggle = (id: string) =>
    setFolded((ids) =>
      ids.includes(id) ? ids.filter((other) => other !== id) : [...ids, id]
    )
  return (
    <ol aria-label="Evidence" className="m-0 flex list-none flex-col gap-3 p-0">
      {rows.map(({ item, stepIndex, stepMessage }) => (
        <li
          key={item.id}
          id={evidenceElementId(ownerId, item.id)}
          aria-current={item.id === highlighted ? "true" : undefined}
          className="flex flex-col gap-1"
        >
          <EvidenceChart
            finding={finding}
            item={item}
            panels={panels}
            highlighted={item.id === highlighted}
            open={!folded.includes(item.id)}
            onToggle={() => toggle(item.id)}
          />
          {onShowStep === undefined ||
          stepIndex === null ||
          folded.includes(item.id) ? null : (
            <button
              type="button"
              onClick={() => onShowStep(stepIndex)}
              className="cursor-pointer self-start rounded-sm px-1 text-left text-xs wrap-anywhere text-muted-foreground underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
            >
              From step {stepIndex + 1}: {stepMessage}
            </button>
          )}
        </li>
      ))}
    </ol>
  )
}
