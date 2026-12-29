import { useLayoutEffect } from "react"

import { useSidebarStore } from "./sidebar-store"

export function useFoldSidebar(folds: boolean) {
  const fold = useSidebarStore((state) => state.foldForPanels)
  useLayoutEffect(() => (folds ? fold() : undefined), [folds, fold])
}
