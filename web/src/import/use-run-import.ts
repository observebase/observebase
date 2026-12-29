import { importFailure, specFailure } from "./errors"
import { useCreateDashboardFromSpec, useImportDashboard } from "./queries"

export function useRunImport() {
  const importDashboard = useImportDashboard()
  const createFromSpec = useCreateDashboardFromSpec()
  const result = importDashboard.data ?? null

  function failure() {
    if (importDashboard.isError) return importFailure(importDashboard.error)
    return createFromSpec.isError ? specFailure(createFromSpec.error) : null
  }

  return {
    result,
    created: result ?? createFromSpec.data ?? null,
    saving: importDashboard.isPending || createFromSpec.isPending,
    error: failure(),
    importDashboard: importDashboard.mutate,
    createFromSpec: createFromSpec.mutate,
    reset: () => {
      importDashboard.reset()
      createFromSpec.reset()
    },
  }
}

export type RunImport = ReturnType<typeof useRunImport>
