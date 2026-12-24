import { toast } from "sonner"

import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import {
  describeSubmitError,
  useCreateObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { planSend, type Opens, type Subject } from "@/conversation/send-plan"

type AskInChat = {
  subject?: Subject | null | undefined
  chatId?: string | undefined
  onSent: (request: ObservebaseRequest, opens: Opens) => void | Promise<void>
  afterSent?: (() => void) | undefined
}

export type Investigation = { from: string; to: string }

export function useAskInChat({
  subject = null,
  chatId,
  onSent,
  afterSent,
}: AskInChat) {
  const create = useCreateObservebaseRequest()

  async function ask(prompt: string, investigate?: Investigation) {
    const plan = planSend(
      { kind: "chat", chatId: chatId ?? null },
      subject,
      { to: "agent", visibleTo: "me" },
      {
        body: prompt,
        clientId: crypto.randomUUID(),
        ...(investigate === undefined
          ? {}
          : { command: "investigate", range: investigate }),
      }
    )
    if ("error" in plan || plan.via !== "chat.turn") return
    try {
      const request = await create.mutateAsync(plan.input)
      await onSent(request, plan.opens)
      afterSent?.()
    } catch (cause) {
      toast.error(describeSubmitError(cause).message)
    }
  }

  return { ask, pending: create.isPending }
}

export function AskAgainButton({
  prompt,
  subject,
  chatId,
  disabled,
  onSent,
  afterSent,
}: {
  prompt: string
  subject?: Subject | null
  chatId?: string | undefined
  disabled: boolean
  onSent: AskInChat["onSent"]
  afterSent?: () => void
}) {
  const { ask, pending } = useAskInChat({ subject, chatId, onSent, afterSent })

  return (
    <DropdownMenuItem
      disabled={disabled || pending}
      aria-busy={pending}
      onClick={() => void ask(prompt)}
    >
      Ask again
    </DropdownMenuItem>
  )
}
