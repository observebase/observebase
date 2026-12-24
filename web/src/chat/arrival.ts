import { useEffect, useState } from "react"

const watched = new Set<string>()

export function watchRun(runId: string) {
  watched.add(runId)
}

export function useArrival(runId: string, working: boolean): boolean {
  const [sawWorking, setSawWorking] = useState(() => watched.has(runId))
  if (working && !sawWorking) setSawWorking(true)
  useEffect(() => {
    if (working) watched.add(runId)
    else if (sawWorking) watched.delete(runId)
  }, [runId, working, sawWorking])
  return sawWorking && !working
}
