import type { ReactNode } from "react"
import { Link } from "@tanstack/react-router"

import { agentRunLink, chatThreadLink } from "@/lib/links"

type Props = {
  chatId: string
  messageId: string
  customAgentId: string | undefined
  className?: string
  "aria-label"?: string
  title?: string
  children: ReactNode
}

export function MessageThreadLink({
  chatId,
  messageId,
  customAgentId,
  children,
  ...rest
}: Props) {
  if (customAgentId === undefined) {
    return (
      <Link {...chatThreadLink(chatId, messageId)} {...rest}>
        {children}
      </Link>
    )
  }
  return (
    <Link {...agentRunLink(customAgentId, messageId)} {...rest}>
      {children}
    </Link>
  )
}
