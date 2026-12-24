import { useQuery } from "@tanstack/react-query"

import { datasourcesQuery } from "@/datasources/queries"

export function useDatasourceName(uid: string): string {
  const sources = useQuery(datasourcesQuery()).data
  return sources?.find((candidate) => candidate.uid === uid)?.name ?? uid
}
