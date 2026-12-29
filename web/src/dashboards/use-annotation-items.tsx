import type { ReactNode } from "react"

import { AddAnnotationItem } from "@/annotations/annotation-controls"
import {
  AnnotationFilterItem,
  useTagFilter,
} from "@/annotations/annotation-filter"

export function useAnnotationItems(
  dashboardId: string,
  canAnnotate: boolean
): ReactNode | null {
  const tagFilter = useTagFilter(dashboardId)
  if (!canAnnotate && tagFilter === null) return null
  return (
    <>
      {canAnnotate ? <AddAnnotationItem /> : null}
      {tagFilter === null ? null : <AnnotationFilterItem filter={tagFilter} />}
    </>
  )
}
