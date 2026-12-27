export const threadLineAttribute = "data-thread-line"

export function threadLineOf(threadId: string): HTMLElement | null {
  return document.querySelector<HTMLElement>(
    `[${threadLineAttribute}="${CSS.escape(threadId)}"]`
  )
}
