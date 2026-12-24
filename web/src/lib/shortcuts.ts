export type ChordEvent = {
  key: string
  metaKey: boolean
  ctrlKey: boolean
  altKey: boolean
  shiftKey: boolean
}

export function isEditableTarget(target: EventTarget | null): boolean {
  if (target === null || !("tagName" in target)) return false
  const { tagName } = target
  return (
    ("isContentEditable" in target && target.isContentEditable === true) ||
    (typeof tagName === "string" &&
      ["INPUT", "TEXTAREA", "SELECT"].includes(tagName))
  )
}

export function isModChord(event: ChordEvent, key: string): boolean {
  return (
    (event.metaKey || event.ctrlKey) &&
    !event.altKey &&
    !event.shiftKey &&
    event.key.toLowerCase() === key.toLowerCase()
  )
}

export function isModEnter(
  event: Pick<ChordEvent, "key" | "metaKey" | "ctrlKey">
): boolean {
  return event.key === "Enter" && (event.metaKey || event.ctrlKey)
}

export function sendsOnEnter(
  event: Pick<ChordEvent, "key" | "shiftKey"> & {
    nativeEvent: { isComposing: boolean }
  },
  coarse: boolean
): boolean {
  return (
    !coarse &&
    event.key === "Enter" &&
    !event.shiftKey &&
    !event.nativeEvent.isComposing
  )
}

export function modChordLabel(userAgent: string, key: string): string {
  const letter = key.toUpperCase()
  return /Mac|iPhone|iPad|iPod/.test(userAgent)
    ? `⌘${letter}`
    : `Ctrl ${letter}`
}
