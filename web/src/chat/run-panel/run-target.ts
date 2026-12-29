import { create } from "zustand"

export type RunTarget = { id: string; evidenceId: string | null }

export const useRunTarget = create<{ target: RunTarget | null }>(() => ({
  target: null,
}))

export function aimRun(id: string, evidenceId: string | null) {
  useRunTarget.setState({ target: { id, evidenceId } })
}
