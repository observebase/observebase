import type { ReactNode } from "react"
import { Link } from "@tanstack/react-router"

import { chatThreadLink, keepAskedRun } from "@/lib/links"

import { useThreadPlacement } from "./thread/thread-placement"

export type ThreadOpensIn =
  | { kind: "chat" }
  | { kind: "agent"; customAgentId: string }
  | { kind: "dashboard" }
  | { kind: "explorer" }

type Props = {
  chatId: string
  messageId: string
  opensIn: ThreadOpensIn
  className?: string
  "aria-label"?: string
  "aria-current"?: "true" | undefined
  title?: string
  onClick?: () => void
  children?: ReactNode
}

function LinkFromChatPage({
  chatId,
  messageId,
  ...rest
}: Omit<Props, "opensIn">) {
  const { at, trace } = useThreadPlacement()
  const keepsTrace = at === "beside" && trace.beside && !trace.insteadOfThread
  return (
    <Link
      {...chatThreadLink(chatId, messageId)}
      search={({ run }: { run?: string }) => (keepsTrace ? { run } : {})}
      {...rest}
    />
  )
}

export function MessageThreadLink({
  chatId,
  messageId,
  opensIn,
  ...rest
}: Props) {
  switch (opensIn.kind) {
    case "chat":
      return (
        <LinkFromChatPage chatId={chatId} messageId={messageId} {...rest} />
      )
    case "agent":
      return (
        <Link
          to="/agents/custom/$customAgentId"
          params={{ customAgentId: opensIn.customAgentId }}
          search={(now) => ({
            ...keepAskedRun(now),
            thread: messageId,
            chat: chatId,
          })}
          {...rest}
        />
      )
    case "explorer":
      return (
        <Link
          to="."
          search={(prev) => ({ ...prev, chat: chatId, thread: messageId })}
          {...rest}
        />
      )
    case "dashboard":
      return (
        <Link
          from="/d/$dashboardId/{-$slug}"
          to="."
          search={(prev) => ({
            ...prev,
            tab: "chat",
            chat: chatId,
            open: messageId,
          })}
          {...rest}
        />
      )
  }
}
