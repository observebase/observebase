import { StatusLabel } from "@/components/status-label"

import {
  kindLabels,
  kindTones,
  subjectSummary,
  type ProblemGroup,
} from "./health-labels"

export function KindSummary({ group }: { group: ProblemGroup }) {
  const summary = subjectSummary(group)
  return (
    <>
      <StatusLabel tone={kindTones[group.kind]}>
        {kindLabels[group.kind]}
      </StatusLabel>
      {summary === null ? null : (
        <span className="font-normal wrap-anywhere">
          <span aria-hidden="true">· </span>
          {summary}
        </span>
      )}
    </>
  )
}
