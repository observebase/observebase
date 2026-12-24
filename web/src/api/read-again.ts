import type { InvalidateQueryFilters, QueryClient } from "@tanstack/react-query"

export async function readAgain(
  queryClient: QueryClient,
  filters: InvalidateQueryFilters
) {
  const onTheirWay = queryClient
    .getQueryCache()
    .findAll({ ...filters, fetchStatus: "fetching" })
  const keepReads = { cancelRefetch: false }
  await queryClient.invalidateQueries(filters, keepReads)
  if (onTheirWay.length === 0) return
  await queryClient.invalidateQueries(
    { predicate: (query) => onTheirWay.includes(query) },
    keepReads
  )
}
