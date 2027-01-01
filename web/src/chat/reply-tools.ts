import { createContext, type ReactNode } from "react"

import type { Message } from "@/comments/thread-queries"

export const ReplyToolsContext = createContext<(message: Message) => ReactNode>(
  () => null
)
