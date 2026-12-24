import { create } from "zustand"

type RevisionsAsked = {
  findingIds: ReadonlySet<string>
  markAsked: (answerId: string) => void
}

export const useRevisionsAsked = create<RevisionsAsked>()((set) => ({
  findingIds: new Set(),
  markAsked: (answerId) =>
    set((state) => ({ findingIds: new Set(state.findingIds).add(answerId) })),
}))
