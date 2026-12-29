import { useLayoutEffect, useRef, type ReactNode } from "react"
import { DOMSerializer, type Node } from "@tiptap/pm/model"

import { AnswerMarkdown } from "@/answers/answer-markdown"
import { cn } from "@/lib/utils"

import { BlockBody } from "../block-list"
import { blockTitle, rowGridClass, spanClass } from "../block-rows"
import type { BlockVersion } from "../page-history-queries"
import { blockAsOf, type BlockThen } from "../page-moments"
import type { Block, Observation } from "../queries"
import { markdownOf } from "./page-rows"
import { textClass } from "./text-class"
import { textDiff, textDiffSchema, type TextPart } from "./text-diff"

const addedClass = "bg-diff-add text-diff-add-foreground"
const removedClass = "bg-diff-del text-diff-del-foreground"

const wordsClass = cn(
  textClass,
  "[&_ins]:bg-diff-add [&_ins]:text-diff-add-foreground [&_ins]:underline [&_ins]:underline-offset-2",
  "[&_del]:bg-diff-del [&_del]:text-diff-del-foreground [&_del]:line-through"
)

const noHeaders = new Map()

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

function TextThen({ then }: { then: BlockThen }) {
  const { before, after } = then
  const wrote = (version: BlockVersion | null) =>
    version === null ? "" : markdownOf(version)
  return (
    <div className="flex flex-col gap-2">
      {textDiff(wrote(before), wrote(after)).map((part, index) => (
        <Part
          key={index}
          part={part}
          agent={(after ?? before)?.agent_text !== false}
        />
      ))}
    </div>
  )
}

const changeNames = {
  added: { text: "Added", className: addedClass },
  removed: { text: "Removed", className: removedClass },
  changed: { text: "Changed", className: "bg-muted text-foreground" },
}

function changeOf({ before, after }: BlockThen) {
  if (before === null) return changeNames.added
  if (after === null) return changeNames.removed
  return JSON.stringify(before.body) === JSON.stringify(after.body)
    ? null
    : changeNames.changed
}

function ObjectThen({
  observation,
  then,
  version,
  onPage,
}: {
  observation: Observation
  then: BlockThen
  version: BlockVersion
  onPage: Block | undefined
}) {
  const change = changeOf(then)
  const block = blockAsOf(observation.id, version, onPage)
  let body: ReactNode
  if (block.kind === "snapshot" && onPage === undefined) {
    body = (
      <p className="rounded-card border border-dashed p-4 text-13 text-muted-foreground">
        A snapshot was here. It is not on the page now, so its picture is not
        shown.
      </p>
    )
  } else {
    body = (
      <BlockBody
        block={block}
        blocks={observation.blocks ?? []}
        headers={noHeaders}
        onCanvas={false}
      />
    )
  }
  return (
    <>
      {change === null ? null : (
        <p
          className={cn(
            "mb-1.5 w-fit rounded-chip px-1.5 text-xs",
            change.className
          )}
        >
          {change.text}
        </p>
      )}
      {body}
    </>
  )
}

export function PageThen({
  observation,
  page,
}: {
  observation: Observation
  page: readonly BlockThen[]
}) {
  if (page.length === 0) {
    return (
      <p className="text-13 text-muted-foreground">
        The page was empty at this time
      </p>
    )
  }
  return (
    <div className="@container">
      <div className={cn(rowGridClass, "gap-y-6")}>
        {page.map((then) => {
          const version = then.after ?? then.before
          if (version === null) return null
          const onPage = observation.blocks?.find(({ id }) => id === then.id)
          return (
            <section
              key={then.id}
              aria-label={blockTitle(
                blockAsOf(observation.id, version, onPage)
              )}
              className={cn("min-w-0", spanClass[version.width])}
            >
              {version.kind === "text" ? (
                <TextThen then={then} />
              ) : (
                <ObjectThen
                  observation={observation}
                  then={then}
                  version={version}
                  onPage={onPage}
                />
              )}
            </section>
          )
        })}
      </div>
    </div>
  )
}
