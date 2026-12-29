import { useMemo } from "react"

import { useDatasources } from "@/datasources/queries"

export function useDatasourceNames(): ReadonlyMap<string, string> {
  const datasources = useDatasources().data
  return useMemo(
    () => new Map((datasources ?? []).map(({ uid, name }) => [uid, name])),
    [datasources]
  )
}
