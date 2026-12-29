import { useEffect, type RefObject } from "react"
import { create } from "zustand"

const useReplyFocus = create<{ threadId: string | null }>()(() => ({
  threadId: null,
}))

export function focusReplyIn(threadId: string): void {
  useReplyFocus.setState({ threadId })
}

export function useFocusReply(
  threadId: string,
  field: RefObject<HTMLTextAreaElement | null>
): void {
  const wanted = useReplyFocus((state) => state.threadId === threadId)
  useEffect(() => {
    if (!wanted) return
    field.current?.focus()
    useReplyFocus.setState({ threadId: null })
  }, [wanted, field])
}
