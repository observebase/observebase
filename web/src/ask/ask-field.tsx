import {
  useId,
  useState,
  type FocusEvent,
  type KeyboardEvent,
  type Ref,
} from "react"
import { LoaderCircleIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Textarea } from "@/components/ui/textarea"
import { useRecall } from "@/chat/prompt-history"

import { askActionLabel } from "./input-mode"

const recentShown = 5

export function AskField({
  value,
  onChange,
  onAsk,
  pending,
  onCancel,
  ref,
}: {
  value: string
  onChange: (value: string) => void
  onAsk: (question: string) => void
  pending: boolean
  onCancel: () => void
  ref?: Ref<HTMLTextAreaElement>
}) {
  const fieldId = useId()
  const recentId = useId()
  const history = useRecall("prompts", value, onChange)
  const [focused, setFocused] = useState(false)
  const recent = history.entries.slice(0, recentShown)
  const recentOpen = focused && value.trim() === "" && recent.length > 0

  function ask() {
    const question = value.trim()
    if (question === "") return
    history.record(question)
    onAsk(question)
  }

  function onKeyDown(event: KeyboardEvent<HTMLTextAreaElement>) {
    if (event.key === "Escape" && pending) {
      event.preventDefault()
      onCancel()
      return
    }
    if (history.onKeyDown(event)) return
    if (
      event.key === "Enter" &&
      !event.shiftKey &&
      !event.nativeEvent.isComposing
    ) {
      event.preventDefault()
      ask()
    }
  }

  function onBlur(event: FocusEvent<HTMLDivElement>) {
    if (!event.currentTarget.contains(event.relatedTarget)) setFocused(false)
  }

  return (
    <div
      className="flex flex-col gap-2"
      onFocus={() => setFocused(true)}
      onBlur={onBlur}
    >
      <label htmlFor={fieldId} className="sr-only">
        Question
      </label>
      <div className="flex items-start gap-2">
        <Textarea
          ref={ref}
          id={fieldId}
          rows={1}
          value={value}
          placeholder="Describe the query"
          aria-controls={recentOpen ? recentId : undefined}
          onChange={(event) => {
            onChange(event.target.value)
            history.stopBrowsing()
          }}
          onClick={history.stopBrowsing}
          onKeyDown={onKeyDown}
          className="max-h-[4.75rem] min-h-8 flex-1 resize-none bg-background py-[5px] narrow:max-h-24 narrow:min-h-11 narrow:py-2.5"
        />
        <Button
          type="button"
          className="narrow:h-11"
          onClick={ask}
          aria-busy={pending}
        >
          {pending ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="motion-safe:animate-spin"
            />
          ) : null}
          {pending ? "Writing query" : askActionLabel}
        </Button>
      </div>
      {recentOpen ? (
        <div
          id={recentId}
          role="group"
          aria-label="Recent"
          className="flex flex-col items-start gap-0.5"
        >
          <p className="text-xs text-muted-foreground">Recent</p>
          {recent.map((question) => (
            <Button
              key={question}
              type="button"
              variant="ghost"
              size="xs"
              className="max-w-full justify-start truncate font-normal"
              onClick={() => onChange(question)}
            >
              {question}
            </Button>
          ))}
        </div>
      ) : null}
    </div>
  )
}
