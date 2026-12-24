import { AddAnnotationItem } from "@/annotations/annotation-controls"
import {
  AnnotationFilterItem,
  useTagFilter,
} from "@/annotations/annotation-filter"

import type { AnnotationItems } from "./more-menu"

export function useAnnotationItems(
  dashboardId: string,
  canAnnotate: boolean
): AnnotationItems | null {
  const tagFilter = useTagFilter(dashboardId)
  if (!canAnnotate && tagFilter === null) return null
  return {
    names: [
      ...(canAnnotate ? ["add annotation"] : []),
      ...(tagFilter === null ? [] : ["annotation filter"]),
    ],
    items: (
      <>
        {canAnnotate ? <AddAnnotationItem /> : null}
        {tagFilter === null ? null : (
          <AnnotationFilterItem filter={tagFilter} />
        )}
      </>
    ),
  }
}
