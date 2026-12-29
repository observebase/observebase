import { Fragment, useMemo } from "react"

import { AgentAnswerText } from "@/answers/agent-answer-text"
import { CiteChip } from "@/answers/cite-chip"
import { ClaimText } from "@/answers/claim-text"
import type { Answer } from "@/answers/queries"
import {
  evidenceItems,
  leadSentence,
  type EvidenceItem,
} from "@/runs/claims-model"

const mostClaimsInAParagraph = 2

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
  const lead = leadSentence(finding)
  if (claims.length === 0) {
    return (
      <div className="text-sm leading-[1.6]">
        <AgentAnswerText markdown={finding.markdown} />
      </div>
    )
  }
  const said = claims.map((claim) => (
    <>
      <ClaimText text={claim.text} />
      {claim.inferred
        ? null
        : claim.evidence.map((id) => (
            <CiteChip
              key={id}
              id={id}
              items={items}
              onPick={() => onPick(id)}
            />
          ))}
    </>
  ))
  const listed = claims.length > mostClaimsInAParagraph
  return (
    <div className="flex flex-col gap-1.5 text-sm leading-[1.6] wrap-anywhere">
      {listed && lead === null ? null : (
        <p>
          {lead === null ? null : <ClaimText text={lead} />}
          {listed
            ? null
            : said.map((claim, index) => (
                <Fragment key={index}>
                  {index === 0 && lead === null ? null : " "}
                  {claim}
                </Fragment>
              ))}
        </p>
      )}
      {listed ? (
        <ul className="m-0 flex list-disc flex-col gap-1.5 pl-[18px]">
          {said.map((claim, index) => (
            <li key={index}>{claim}</li>
          ))}
        </ul>
      ) : null}
    </div>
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
      <Said finding={finding} items={items} onPick={onPick} />
      {finding.suggested_change === null ? null : (
        <p className="text-sm leading-[1.6] wrap-anywhere">
          Suggested change: {finding.suggested_change}
        </p>
      )}
    </>
  )
}
