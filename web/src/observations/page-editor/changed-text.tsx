import { useLayoutEffect, useRef } from "react"
import { DOMSerializer, type Node } from "@tiptap/pm/model"

import { AnswerMarkdown } from "@/answers/answer-markdown"
import { cn } from "@/lib/utils"

import { textClass } from "./text-class"
import { textDiff, textDiffSchema, type TextPart } from "./text-diff"

export const addedClass = "bg-diff-add text-diff-add-foreground"
export const removedClass = "bg-diff-del text-diff-del-foreground"

const wordsClass = cn(
  textClass,
  "[&_ins]:bg-diff-add [&_ins]:text-diff-add-foreground [&_ins]:underline [&_ins]:underline-offset-2",
  "[&_del]:bg-diff-del [&_del]:text-diff-del-foreground [&_del]:line-through"
)

function ChangedPiece({ piece }: { piece: Node }) {
  const host = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => {
    host.current?.replaceChildren(
      DOMSerializer.fromSchema(textDiffSchema).serializeNode(piece)
    )
  }, [piece])
  return <div ref={host} className={wordsClass} />
}

function Part({ part, agent }: { part: TextPart; agent: boolean }) {
  if (part.kind === "changed") return <ChangedPiece piece={part.piece} />
  const text = <AnswerMarkdown markdown={part.markdown} agent={agent} />
  if (part.kind === "same") return text
  const Mark = part.kind === "added" ? "ins" : "del"
  return (
    <Mark
      className={cn(
        "block rounded-control px-1.5 py-0.5",
        part.kind === "added"
          ? cn(addedClass, "underline underline-offset-2")
          : cn(removedClass, "line-through")
      )}
    >
      <span className="sr-only">
        {part.kind === "added" ? "Added: " : "Removed: "}
      </span>
      {text}
    </Mark>
  )
}

export default function ChangedText({
  before,
  after,
  agent,
}: {
  before: string
  after: string
  agent: boolean
}) {
  return (
    <div className="flex flex-col gap-2">
      {textDiff(before, after).map((part, index) => (
        <Part key={index} part={part} agent={agent} />
      ))}
    </div>
  )
}
