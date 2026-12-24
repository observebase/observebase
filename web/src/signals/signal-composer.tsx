import { turnScopeOf, type ScopeDraft } from "@/scope/scope"
import { Composer } from "@/conversation/composer"
import { ungated } from "@/conversation/delivery"
import { useComposer } from "@/conversation/use-composer"
import { useOpenSentTurn } from "@/chat/open-sent"

import { dockRows } from "./query-box"
import { signalText, type Signal } from "./signal"

export function SignalComposer({
  signal,
  scope,
  attached,
  onDetach,
  disabled,
}: {
  signal: Signal
  scope: ScopeDraft
  attached: boolean
  onDetach: () => void
  disabled: boolean
}) {
  const text = signalText[signal]
  const contextChips = attached
    ? [
        {
          id: "signal",
          label: text.allSources,
          onRemove: onDetach,
          removeLabel: `Remove ${text.allSources}`,
        },
      ]
    : []
  const model = useComposer({
    subject: null,
    place: { kind: "chat", chatId: null },
    scope: { ...turnScopeOf(scope), ...(attached ? { signal } : {}) },
    contextChips,
    offersSearch: attached,
    gate: ungated,
    onSent: useOpenSentTurn(),
  })
  return (
    <Composer
      model={model}
      size="full"
      rows={dockRows}
      disabled={disabled}
      contextChips={contextChips}
      placeholder={text.placeholder}
      autoFocus
    />
  )
}
