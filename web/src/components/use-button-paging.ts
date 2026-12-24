import { useState } from "react"

import type { PagerNavigation } from "@/components/pager"
import { defaultPageSize, type PageSize } from "@/lib/paging"

export type ButtonPaging = {
  page: number
  pageSize: PageSize
  navigation: Extract<PagerNavigation, { kind: "buttons" }>
}

export function useButtonPaging(): ButtonPaging {
  const [paging, setPaging] = useState<{ page: number; pageSize: PageSize }>({
    page: 1,
    pageSize: defaultPageSize,
  })
  return {
    ...paging,
    navigation: {
      kind: "buttons",
      onPage: (page) => setPaging((current) => ({ ...current, page })),
      onPageSize: (pageSize) => setPaging({ page: 1, pageSize }),
    },
  }
}
