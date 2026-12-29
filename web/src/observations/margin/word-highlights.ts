import "./word-highlights.css"

const names = { open: "commented-words", active: "commented-words-active" }

export type MarkedWords = { key: string; range: Range }

export function paintWords(
  words: readonly MarkedWords[],
  active: string | null
) {
  if (typeof Highlight === "undefined") return
  const rangesOf = (isWanted: (key: string) => boolean) =>
    words.filter(({ key }) => isWanted(key)).map(({ range }) => range)
  CSS.highlights.set(
    names.open,
    new Highlight(...rangesOf((key) => key !== active))
  )
  CSS.highlights.set(
    names.active,
    new Highlight(...rangesOf((key) => key === active))
  )
}

export function clearWords() {
  if (typeof Highlight === "undefined") return
  CSS.highlights.delete(names.open)
  CSS.highlights.delete(names.active)
}

export function wordsAt(
  words: readonly MarkedWords[],
  x: number,
  y: number
): string | null {
  const hit = words.find(({ range }) =>
    [...range.getClientRects()].some(
      ({ left, right, top, bottom }) =>
        x >= left && x <= right && y >= top && y <= bottom
    )
  )
  return hit?.key ?? null
}

const clicksOnWords = new WeakSet<Event>()

export function markClickOnWords(event: Event) {
  clicksOnWords.add(event)
}

export function isClickOnWords(event: Event): boolean {
  return clicksOnWords.has(event)
}
