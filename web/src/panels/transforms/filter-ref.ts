import type { Transform } from "@/spec"

import { copyFrame, type PreparedFrame } from "./names"

type FilterRefOptions = Extract<Transform, { type: "filterByRefId" }>

export function filterByRefId(
  frames: PreparedFrame[],
  { include }: FilterRefOptions
): PreparedFrame[] {
  const kept = new Set(include)
  return frames.filter((frame) => kept.has(frame.ref)).map(copyFrame)
}
