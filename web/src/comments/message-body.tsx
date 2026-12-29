import { Fragment, memo, useMemo } from "react"

import type { components } from "@/api/schema.gen"

import {
  CommentMarkdown,
  markerFor,
  withoutMarkers,
  type Chip,
} from "./comment-markdown"
import { mentionName, mentionSegments } from "./mentions"

type Mention = components["schemas"]["Mention"]

export const noMentions: readonly Mention[] = []

export function MentionChip({ name, kind }: { name: string; kind: string }) {
  return (
    <span
      data-mention={kind}
      className="rounded-chip bg-primary-container px-[3px] font-semibold text-on-primary-container"
    >
      @{name}
    </span>
  )
}

function literal(raw: string): string {
  return withoutMarkers(raw).replace(/[\\[\]()]/g, "\\$&")
}

function markdownOf(body: string, mentions: readonly Mention[]) {
  const chips: Chip[] = []
  const markdown = mentionSegments(body)
    .map((segment) => {
      if (segment.kind === "text") return withoutMarkers(segment.text)
      const name = mentionName(segment, mentions)
      if (name === null) return literal(segment.raw)
      chips.push({
        label: `@${name}`,
        node: <MentionChip name={name} kind={segment.ref.kind} />,
      })
      return markerFor(chips.length - 1)
    })
    .join("")
  return { markdown, chips }
}

export const MessageBody = memo(function MessageBody({
  body,
  mentions,
  markdown = false,
  showsAddresses = false,
}: {
  body: string
  mentions: readonly Mention[]
  markdown?: boolean
  showsAddresses?: boolean
}) {
  const parsed = useMemo(
    () => (markdown ? markdownOf(body, mentions) : null),
    [markdown, body, mentions]
  )
  if (parsed !== null) {
    return (
      <CommentMarkdown
        markdown={parsed.markdown}
        chips={parsed.chips}
        showsAddresses={showsAddresses}
      />
    )
  }
  return (
    <>
      {mentionSegments(body).map((segment, index) => {
        if (segment.kind === "text") {
          return <Fragment key={index}>{segment.text}</Fragment>
        }
        const name = mentionName(segment, mentions)
        if (name === null) return <Fragment key={index}>{segment.raw}</Fragment>
        return <MentionChip key={index} name={name} kind={segment.ref.kind} />
      })}
    </>
  )
})
