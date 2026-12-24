import { roleAtLeast } from "@/lib/roles"
import { useRouteContext } from "@tanstack/react-router"
import { CrosshairIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { useAskInChat } from "@/chat/ask-again"
import { useChat } from "@/chat/chats-queries"
import type { Subject } from "@/conversation/send-plan"
import type { Answer } from "@/answers/queries"
import { useRerunRequest, type ObservebaseRequest } from "@/observebase/queries"

import type { LeadMoment } from "./claims-model"
import { useChatPins } from "./evidence-context"
import { investigation } from "./lead-chart-model"
import { RerunForm } from "./rerun-form"

function chatSubject(
  chat:
    { dashboard_id: string | null; observation_id: string | null } | undefined
): Subject | null {
  if (chat?.dashboard_id != null)
    return { kind: "dashboard", id: chat.dashboard_id }
  if (chat?.observation_id != null)
    return { kind: "observation", id: chat.observation_id }
  return null
}

function noop() {}

export function InvestigateMoment({
  chatId,
  moment,
  finding,
  className,
}: {
  chatId: string
  moment: LeadMoment
  finding: Pick<Answer, "from" | "to">
  className?: string | undefined
}) {
  const chat = useChat(chatId).data?.chat
  const pins = useChatPins()
  const { ask, pending } = useAskInChat({
    subject: chatSubject(chat),
    chatId,
    onSent: noop,
  })
  if (chat === undefined || chat.read_only) return null
  const sent = investigation(moment, finding)
  const busy = pins !== null && pins.ask === null
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      className={className}
      disabled={pending || busy}
      focusableWhenDisabled
      aria-busy={pending}
      aria-label={`Investigate what started at ${moment.clock}`}
      onClick={() => void ask(sent.prompt, sent.window)}
    >
      <CrosshairIcon aria-hidden="true" />
      Investigate {moment.clock}
    </Button>
  )
}

export function RerunPanel({
  request,
  onClose,
}: {
  request: ObservebaseRequest
  onClose: () => void
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const rerun = useRerunRequest(request.id)
  return (
    <RerunForm
      request={request}
      admin={roleAtLeast(principal.role, "admin")}
      pending={rerun.isPending}
      problem={rerun.error}
      onCancel={onClose}
      onSubmit={(input) => rerun.mutate(input, { onSuccess: onClose })}
    />
  )
}
