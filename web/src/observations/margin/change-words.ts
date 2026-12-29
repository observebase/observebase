import { sequenceDiff } from "@/lib/sequence-diff"
import { plainText } from "@/search/plain-text"

const longest = 200

function wordsOf(markdown: string): string[] {
  return plainText(markdown)
    .split(/\s+/)
    .filter((word) => word !== "")
}

function clipped(words: readonly string[]): string {
  const text = words.join(" ")
  return text.length <= longest ? text : `${text.slice(0, longest)}...`
}

export function changeWords(before: string, after: string): string {
  const steps = sequenceDiff(wordsOf(before), wordsOf(after), (a, b) => a === b)
  const wordsIn = (kind: "add" | "del") =>
    clipped(steps.filter((step) => step.kind === kind).map(({ item }) => item))
  const [removed, added] = [wordsIn("del"), wordsIn("add")]
  const parts = [
    removed === "" ? null : `Removes "${removed}".`,
    added === "" ? null : `Adds "${added}".`,
  ].filter((part) => part !== null)
  return parts.length === 0 ? "Changes only the formatting." : parts.join(" ")
}
