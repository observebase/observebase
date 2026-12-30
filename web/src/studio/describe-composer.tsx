import { useEffect, useState } from "react"

import { Composer } from "@/conversation/composer"
import { ungated } from "@/conversation/delivery"
import { useComposer } from "@/conversation/use-composer"

type Props = {
  revising: boolean
  pending: boolean
  problem: string | null
  onSend: (request: string) => Promise<boolean>
  initialText?: string
  onTextChange?: (text: string) => void
  changing?: boolean
  focusToken?: number
}

const wording = {
  agent: {
    label: "Describe the agent",
    send: "Draft the agent",
    form: "Describe an agent",
    placeholder: "Describe the agent you want",
  },
  change: {
    label: "Describe the change",
    send: "Ask for the change",
    form: "Describe a change",
    placeholder: "Describe what should change",
  },
  revise: {
    label: "Ask for a change",
    send: "Ask for the change",
    form: "Change the draft",
    placeholder: "Ask for a change",
  },
  reviseChange: {
    label: "Ask for a change",
    send: "Ask for the change",
    form: "Change the draft",
    placeholder: "Ask for another modification",
  },
}

function wordsFor(revising: boolean, changing: boolean) {
  if (revising) return changing ? wording.reviseChange : wording.revise
  return changing ? wording.change : wording.agent
}

export function DescribeComposer({
  revising,
  pending,
  problem,
  onSend,
  initialText = "",
  onTextChange,
  changing = false,
  focusToken = 0,
}: Props) {
  const [text, setText] = useState(initialText)
  const words = wordsFor(revising, changing)
  const model = useComposer({
    subject: null,
    place: { kind: "studio" },
    gate: ungated,
    draft: {
      value: text,
      onChange: (next) => {
        setText(next)
        onTextChange?.(next)
      },
    },
    busy: pending,
    problem,
    handOver: onSend,
    onSent: () => undefined,
  })
  const { field } = model

  useEffect(() => {
    if (focusToken > 0) field.current?.focus()
  }, [focusToken, field])

  return (
    <Composer
      model={model}
      size="full"
      rows={revising ? 1 : 3}
      label={words.label}
      formLabel={words.form}
      sendLabel={words.send}
      placeholder={words.placeholder}
      autoFocus={initialText !== ""}
    />
  )
}
