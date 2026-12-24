import { selectedRangeId } from "@/annotations/markers"
import type { Annotation } from "@/annotations/queries"
import type { Answer } from "@/answers/queries"
import { browserZoneName } from "@/lib/time"

import type { LeadMoment } from "./claims-model"

export type Brush = { from: string; to: string }

function drawn(
  id: string,
  from: string,
  to: string | null,
  text: string,
  actor: Annotation["actor"],
  at: string
): Annotation {
  return {
    id,
    dashboard_id: null,
    panel_id: null,
    time_from: from,
    time_to: to,
    text,
    tags: [],
    created_by: actor?.id ?? null,
    created_by_name: actor?.name ?? null,
    actor,
    created_at: at,
  }
}

export function momentAnnotation(
  moment: LeadMoment,
  finding: Pick<Answer, "id" | "actor" | "created_at">
): Annotation {
  return drawn(
    `moment-${finding.id}`,
    moment.at,
    null,
    moment.label,
    finding.actor,
    finding.created_at
  )
}

export function brushAnnotation(brush: Brush): Annotation {
  return drawn(
    selectedRangeId,
    brush.from,
    brush.to,
    "Your selection",
    null,
    brush.to
  )
}

export function investigation(
  moment: LeadMoment,
  finding: Pick<Answer, "from" | "to">,
  zone?: string
): { prompt: string; window: { from: string; to: string } } {
  const at = `${moment.clock} ${browserZoneName(new Date(moment.at), zone)}`
  return {
    prompt:
      moment.trigger === null
        ? `Investigate what started at ${at}.`
        : `Investigate what started at ${at}, around ${moment.trigger}.`,
    window: {
      from: String(Date.parse(finding.from)),
      to: String(Date.parse(finding.to)),
    },
  }
}
