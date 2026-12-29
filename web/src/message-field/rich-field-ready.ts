import { create } from "zustand"

import { loadRichField } from "./load-rich-field"

type RichField = Awaited<ReturnType<typeof loadRichField>>

const useStore = create<{ RichField: RichField | null }>()(() => ({
  RichField: null,
}))

let loading = false

export function startLoadingRichField() {
  if (loading) return
  loading = true
  loadRichField().then(
    (RichField) => useStore.setState({ RichField }),
    () => {
      loading = false
    }
  )
}

export function useLoadedRichField(): RichField | null {
  return useStore((state) => state.RichField)
}
