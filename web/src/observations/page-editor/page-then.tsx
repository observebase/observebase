import { useEffect, useRef, type ReactNode } from "react"

import { cn } from "@/lib/utils"

import { BlockBody } from "../block-list"
import { blockTitle, rowGridClass, spanClass } from "../block-rows"
import type { BlockVersion } from "../page-history-queries"
import { blockAsOf, type BlockThen } from "../page-moments"
import type { Block, Observation } from "../queries"
import ChangedText, { addedClass, removedClass } from "./changed-text"
import { markdownOf } from "./page-rows"

const noHeaders = new Map()

function TextThen({ then: { before, after } }: { then: BlockThen }) {
  const wrote = (version: BlockVersion | null) =>
    version === null ? "" : markdownOf(version)
  return (
    <ChangedText
      before={wrote(before)}
      after={wrote(after)}
      agent={(after ?? before)?.agent_text !== false}
    />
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
  const firstChange = useRef<HTMLElement>(null)
  const firstChangedId = page.find((then) => changeOf(then) !== null)?.id
  useEffect(() => {
    firstChange.current?.scrollIntoView({ block: "center" })
  }, [page])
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
              ref={then.id === firstChangedId ? firstChange : undefined}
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
