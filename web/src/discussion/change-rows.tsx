import { useState } from "react"
import { ChevronDownIcon, ChevronRightIcon } from "lucide-react"

import { EntryAction, EntryFrame, EntryMeta } from "@/activity/entry-frame"
import { actingLine, markOf } from "@/lib/author"

import type { DiscussionChange } from "./discussion-model"

type OnSelect = ((id: string) => void) | undefined

export function ChangeRow({
  change: { actor, verb, at, subject, detail },
  nested = false,
  onSelect,
}: {
  change: DiscussionChange
  nested?: boolean
  onSelect: OnSelect
}) {
  return (
    <EntryFrame
      avatar={markOf(actor)}
      who={actor.label}
      acting={actingLine(actor)}
      verb={verb}
      at={at}
      nested={nested}
      panel={
        subject === null
          ? undefined
          : { title: subject.title, onSelect: () => onSelect?.(subject.id) }
      }
    >
      {detail === null ? null : <EntryMeta>{detail}</EntryMeta>}
    </EntryFrame>
  )
}

export function PageEditsRow({
  changes,
  at,
  onSelect,
}: {
  changes: [DiscussionChange, ...DiscussionChange[]]
  at: string
  onSelect: OnSelect
}) {
  const [isOpen, setIsOpen] = useState(false)
  const [first] = changes
  if (changes.length === 1) {
    return <ChangeRow change={first} onSelect={onSelect} />
  }
  return (
    <EntryFrame
      avatar={markOf(first.actor)}
      who={first.actor.label}
      acting={actingLine(first.actor)}
      verb="edited the page"
      at={at}
    >
      <EntryAction
        className="self-start"
        icon={
          isOpen ? (
            <ChevronDownIcon aria-hidden="true" />
          ) : (
            <ChevronRightIcon aria-hidden="true" />
          )
        }
        aria-expanded={isOpen}
        onClick={() => setIsOpen(!isOpen)}
      >
        {changes.length} changes
      </EntryAction>
      {isOpen ? (
        <ol aria-label="Changes to the page">
          {changes.map((change) => (
            <ChangeRow
              key={change.key}
              change={change}
              nested
              onSelect={onSelect}
            />
          ))}
        </ol>
      ) : null}
    </EntryFrame>
  )
}
