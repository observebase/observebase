import { useId, useState, type KeyboardEvent } from "react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import { isModEnter } from "@/lib/shortcuts"

import { addProblemText } from "./block-rows"
import { PageBar, type PanelSources } from "./page-bar"
import { useAddBlock, type Observation } from "./queries"
import { useUnsentText } from "./unsent-text"

function SuggestedText({
  observation,
  text,
  onText,
  onAdded,
  onClose,
}: {
  observation: Observation
  text: string
  onText: (text: string) => void
  onAdded: (blockId: string) => void
  onClose: () => void
}) {
  const problemId = useId()
  const add = useAddBlock(observation.id)
  const problem = add.error === null ? null : addProblemText(add.error)
  const isEmpty = text.trim() === ""

  function submit() {
    if (isEmpty || add.isPending) return
    add.mutate(
      { kind: "text", body: { markdown: text } },
      {
        onSuccess: ({ block }) => {
          onText("")
          onClose()
          onAdded(block.id)
        },
      }
    )
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (isModEnter(event)) {
      event.preventDefault()
      submit()
    } else if (event.key === "Escape") {
      event.stopPropagation()
      onClose()
    }
  }

  return (
    <div className="flex flex-col gap-2">
      <Textarea
        aria-label="Suggested text"
        aria-describedby={problem === null ? undefined : problemId}
        aria-invalid={problem !== null}
        autoFocus
        className="min-h-24"
        placeholder="Write the text to suggest. An editor keeps it or discards it."
        value={text}
        readOnly={add.isPending}
        onChange={(event) => onText(event.target.value)}
        onKeyDown={onKeyDown}
      />
      {observation.state === "resolved" ? (
        <p className="text-xs text-muted-foreground">
          This observation is resolved. A block you suggest waits for an editor
          to keep it.
        </p>
      ) : null}
      {problem === null ? null : (
        <p id={problemId} role="alert" className="text-sm text-destructive">
          {problem}
        </p>
      )}
      <div className="flex items-center gap-2">
        <Button
          size="sm"
          focusableWhenDisabled
          disabled={isEmpty || add.isPending}
          aria-busy={add.isPending}
          onClick={submit}
        >
          Suggest
        </Button>
        <Button
          variant="ghost"
          size="sm"
          onClick={() => {
            onText("")
            onClose()
          }}
        >
          Cancel
        </Button>
      </div>
    </div>
  )
}

export function SuggestBar({
  observation,
  panels,
  onAdded,
  onAsk,
}: {
  observation: Observation
  panels: PanelSources
  onAdded: (blockId: string) => void
  onAsk: () => void
}) {
  const { value: text, onChange: setText } = useUnsentText(
    `page:${observation.id}`
  )
  const [isWriting, setIsWriting] = useState(text !== "")
  const freeze = useAddBlock(observation.id)
  return (
    <>
      {isWriting ? (
        <SuggestedText
          observation={observation}
          text={text}
          onText={setText}
          onAdded={onAdded}
          onClose={() => setIsWriting(false)}
        />
      ) : null}
      <PageBar
        observationId={observation.id}
        blocks={observation.blocks ?? []}
        panels={panels}
        freezing={freeze.isPending}
        onFreeze={(block) =>
          freeze.mutate(
            {
              kind: "snapshot",
              from_block_id: block.id,
              position: block.position + 1,
            },
            {
              onSuccess: (added) => onAdded(added.block.id),
              onError: (error) => toast.error(addProblemText(error)),
            }
          )
        }
        onText={() => setIsWriting(true)}
        onAsk={onAsk}
        canComment
        arranging={false}
      />
    </>
  )
}
