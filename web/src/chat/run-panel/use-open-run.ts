import { useNavigate } from "@tanstack/react-router"

import { bringTraceForward } from "./trace-holder"

type RunSearch = { run?: string | undefined; runView?: "page" | undefined }

function useRunSearch(): (patch: RunSearch) => void {
  const navigate = useNavigate()
  return (patch) =>
    void navigate({
      to: ".",
      search: (previous) => ({ ...previous, ...patch }),
    })
}

export function useOpenRun(): (runId: string) => void {
  const update = useRunSearch()
  return (runId) => {
    bringTraceForward()
    update({ run: runId })
  }
}

export function useCloseRun(): () => void {
  const update = useRunSearch()
  return () => update({ run: undefined, runView: undefined })
}

export function useRunPageView(): (page: boolean) => void {
  const update = useRunSearch()
  return (page) => update({ runView: page ? "page" : undefined })
}
