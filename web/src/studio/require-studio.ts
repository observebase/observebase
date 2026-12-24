import { redirect } from "@tanstack/react-router"
import type { QueryClient } from "@tanstack/react-query"

import { meQuery } from "@/api/me"

async function studioOffered(queryClient: QueryClient) {
  const me = await queryClient
    .query({ ...meQuery(), staleTime: "static" })
    .catch(() => undefined)
  return me?.studio !== false
}

export async function requireStudio({
  context,
}: {
  context: { queryClient: QueryClient }
}) {
  if (!(await studioOffered(context.queryClient))) {
    throw redirect({ to: "/agents", replace: true })
  }
}
