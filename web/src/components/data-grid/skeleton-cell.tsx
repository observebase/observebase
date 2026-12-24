import type { ReactNode } from "react"

import { Skeleton } from "@/components/ui/skeleton"

export type SkeletonRow = { kind: "skeleton"; id: string }

export function skeletonRows(count: number): SkeletonRow[] {
  return Array.from({ length: count }, (_, index) => ({
    kind: "skeleton",
    id: `skeleton:${index}`,
  }))
}

function isKind<R extends { kind: string }, K extends R["kind"]>(
  row: R,
  kind: K
): row is Extract<R, { kind: K }> {
  return row.kind === kind
}

export function dataCell<R extends { kind: string }, K extends R["kind"]>(
  kind: K,
  skeletonClassName: string,
  render: (row: Extract<R, { kind: K }>) => ReactNode
) {
  return (row: R): ReactNode =>
    isKind(row, kind) ? (
      render(row)
    ) : row.kind === "skeleton" ? (
      <Skeleton className={skeletonClassName} />
    ) : null
}
