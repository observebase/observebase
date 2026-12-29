import { useMemo } from "react"

import { AgentAnswerText } from "@/answers/agent-answer-text"
import { CiteChip } from "@/answers/cite-chip"
import { ClaimText } from "@/answers/claim-text"
import type { Answer } from "@/answers/queries"
import {
  evidenceItems,
  splitLead,
  type EvidenceItem,
} from "@/runs/claims-model"

const mostClaimsTheLeadCovers = 2

function Cites({
  ids,
  items,
  onPick,
}: {
  ids: readonly string[]
  items: readonly EvidenceItem[]
  onPick: (id: string) => void
}) {
  return ids.map((id) => (
    <CiteChip key={id} id={id} items={items} onPick={() => onPick(id)} />
  ))
}

function Said({
  finding,
  items,
  onPick,
}: {
  finding: Answer
  items: readonly EvidenceItem[]
  onPick: (id: string) => void
}) {
  const claims = finding.claims ?? []
  const { lead, rest } = splitLead(finding.markdown)
  const cited = claims.map(({ text, inferred, evidence }) => ({
    text,
    ids: inferred ? [] : evidence,
  }))
  const allCited = [...new Set(cited.flatMap(({ ids }) => ids))]
  const listed =
    claims.length > mostClaimsTheLeadCovers &&
    !finding.markdown.trim().includes("\n")
  if (allCited.length === 0 && !listed) {
    return <AgentAnswerText markdown={finding.markdown} />
  }
  return (
    <>
      {lead === null ? null : (
        <p className="max-w-message">
          <ClaimText text={lead} />
          {listed ? null : (
            <Cites ids={allCited} items={items} onPick={onPick} />
          )}
        </p>
      )}
      {rest === "" ? null : <AgentAnswerText markdown={rest} />}
      {lead === null && !listed ? (
        <p className="max-w-message">
          <Cites ids={allCited} items={items} onPick={onPick} />
        </p>
      ) : null}
      {listed ? (
        <ul className="m-0 flex max-w-message list-disc flex-col gap-1.5 pl-[18px]">
          {cited.map(({ text, ids }, index) => (
            <li key={index}>
              <ClaimText text={text} />
              <Cites ids={ids} items={items} onPick={onPick} />
            </li>
          ))}
        </ul>
      ) : null}
    </>
  )
}

export function AnswerText({
  finding,
  onPick,
}: {
  finding: Answer
  onPick: (id: string) => void
}) {
  const items = useMemo(() => evidenceItems(finding), [finding])
  return (
    <>
      <div className="flex flex-col gap-1.5 text-sm leading-[1.6] wrap-anywhere">
        <Said finding={finding} items={items} onPick={onPick} />
      </div>
      {finding.suggested_change === null ? null : (
        <p className="max-w-message text-sm leading-[1.6] wrap-anywhere">
          Suggested change: {finding.suggested_change}
        </p>
      )}
    </>
  )
}
