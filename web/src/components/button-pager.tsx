import { useEffect } from "react"

import { Pager } from "@/components/pager"
import { offsetPageState } from "@/lib/paging"
import type { ButtonPaging } from "@/components/use-button-paging"

export function ButtonPager({
  paging,
  total,
  atLeast = false,
  noun,
  busy,
}: {
  paging: ButtonPaging
  total: number
  atLeast?: boolean
  noun: string
  busy: boolean
}) {
  const { page, pageSize, navigation } = paging
  const lastPage = Math.max(1, Math.ceil(total / pageSize))
  useEffect(() => {
    if (total > 0 && page > lastPage) navigation.onPage(lastPage)
  }, [total, page, lastPage, navigation])
  return (
    <Pager
      state={{
        ...offsetPageState({
          page: paging.page,
          pageSize: paging.pageSize,
          total,
        }),
        totalRelation: atLeast ? "gte" : "eq",
      }}
      noun={noun}
      qualifier=""
      busy={busy}
      navigation={paging.navigation}
    />
  )
}
