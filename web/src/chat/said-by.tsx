import type { ReactNode } from "react"

import { AuthorMark } from "@/components/author-mark"
import { BylineName } from "@/components/byline-name"
import {
  actingLine,
  isChatAgentMark,
  markOf,
  type Actor,
  type AuthorMarkModel,
} from "@/lib/author"

export type Speaker = {
  mark: AuthorMarkModel
  name: string
  acting?: string | null
}

export function speakerOf(actor: Actor): Speaker {
  return {
    mark: markOf(actor),
    name: actor.label,
    acting: actingLine(actor),
  }
}

export function SaidBy({
  speaker: { mark, name, acting = null },
  group,
  children,
}: {
  speaker: Speaker
  group: boolean
  children: ReactNode
}) {
  if (!group && isChatAgentMark(mark)) {
    return <div className="min-w-0 flex-1">{children}</div>
  }
  return (
    <>
      <div className="pt-px">
        <AuthorMark mark={mark} />
      </div>
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline gap-2">
          <BylineName
            name={name}
            acting={acting}
            className="text-13 font-semibold"
          />
        </div>
        {children}
      </div>
    </>
  )
}
