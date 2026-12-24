import type { Principal, Session } from "./auth"

export type SessionState =
  | { status: "unknown" }
  | { status: "checking" }
  | { status: "signed_in"; principal: Principal }
  | { status: "outside" }
  | { status: "signed_out" }
  | { status: "ended" }

export type SessionEvent =
  | { type: "check_started" }
  | { type: "check_failed" }
  | { type: "answered"; session: Session }
  | { type: "left" }

export const unknownSession: SessionState = { status: "unknown" }

export function reduceSession(
  state: SessionState,
  event: SessionEvent
): SessionState {
  switch (event.type) {
    case "check_started":
      return state.status === "unknown" ? { status: "checking" } : state
    case "check_failed":
      return state.status === "checking" ? unknownSession : state
    case "answered":
      if (event.session.authenticated) {
        const { principal } = event.session
        return principal === null
          ? { status: "outside" }
          : { status: "signed_in", principal }
      }
      return state.status === "signed_in" ||
        state.status === "outside" ||
        state.status === "ended"
        ? { status: "ended" }
        : { status: "signed_out" }
    case "left":
      return { status: "signed_out" }
  }
}

export function agreesWith(state: SessionState, session: Session): boolean {
  if (!session.authenticated) {
    return state.status === "signed_out" || state.status === "ended"
  }
  const { principal } = session
  if (principal === null) return state.status === "outside"
  return (
    state.status === "signed_in" &&
    state.principal.id === principal.id &&
    state.principal.role === principal.role
  )
}
