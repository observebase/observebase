import type { ReactNode } from "react"
import { Link } from "@tanstack/react-router"

import { agentRunLink, keepAskedRun } from "@/lib/links"

export type ThreadPlace =
  | { kind: "chat"; chatId: string; threadId: string }
  | { kind: "agent"; customAgentId: string; threadId: string }
  | {
      kind: "agent-chat"
      customAgentId: string
      chatId: string
      threadId: string
    }
  | {
      kind: "observation"
      observationId: string
      chatId: string
      threadId: string
    }

type PlaceLinkProps = {
  place: ThreadPlace
  to: "back" | "parent" | "expand"
  className?: string | undefined
  "aria-label"?: string | undefined
  title?: string | undefined
  onClick?: (() => void) | undefined
  children?: ReactNode
}

export function PlaceLink({ place, to, children, ...rest }: PlaceLinkProps) {
  if (place.kind === "agent" && to === "expand") {
    return (
      <Link
        {...agentRunLink(place.customAgentId, place.threadId)}
        search={keepAskedRun}
        {...rest}
      >
        {children}
      </Link>
    )
  }
  if (
    place.kind === "agent" ||
    (place.kind === "agent-chat" && to !== "expand")
  ) {
    return (
      <Link
        to="/agents/custom/$customAgentId"
        params={{ customAgentId: place.customAgentId }}
        search={keepAskedRun}
        {...rest}
      >
        {children}
      </Link>
    )
  }
  if (place.kind === "observation" && to !== "expand") {
    return (
      <Link
        to="/o/$observationId"
        params={{ observationId: place.observationId }}
        search={{ thread: undefined }}
        {...rest}
      >
        {children}
      </Link>
    )
  }
  const { chatId, threadId } = place
  if (to === "expand") {
    return (
      <Link
        to="/chats/$chatId/t/$threadId"
        params={{ chatId, threadId }}
        search={{ view: "page" }}
        {...rest}
      >
        {children}
      </Link>
    )
  }
  return to === "back" ? (
    <Link
      to="/chats/$chatId"
      params={{ chatId }}
      search={{ message: threadId }}
      {...rest}
    >
      {children}
    </Link>
  ) : (
    <Link to="/chats/$chatId" params={{ chatId }} {...rest}>
      {children}
    </Link>
  )
}
