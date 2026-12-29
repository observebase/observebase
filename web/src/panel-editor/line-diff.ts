import { sequenceDiff } from "@/lib/sequence-diff"

export type DiffLine = { kind: "same" | "add" | "del"; text: string }

export function lineDiff(before: string, after: string): DiffLine[] {
  const linesOf = (text: string) => (text === "" ? [] : text.split("\n"))
  return sequenceDiff(linesOf(before), linesOf(after)).map(
    ({ kind, item }) => ({ kind, text: item })
  )
}
