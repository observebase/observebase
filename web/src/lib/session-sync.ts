import type { QueryClient } from "@tanstack/react-query"

import { refreshSession, signedInPrincipalId, type Session } from "./auth"

export async function followSession(
  router: { invalidate: () => Promise<void> },
  queryClient: QueryClient
): Promise<Session> {
  const before = signedInPrincipalId()
  const { session, changed } = await refreshSession()
  if (!changed) return session
  void router.invalidate()
  const now = signedInPrincipalId()
  const isAnotherPerson =
    before !== undefined && now !== undefined && now !== before
  if (isAnotherPerson) void queryClient.resetQueries()
  else void queryClient.invalidateQueries()
  return session
}

export function catchUpWithSession(
  router: { invalidate: () => Promise<void> },
  queryClient: QueryClient
) {
  followSession(router, queryClient).catch(() => undefined)
}
