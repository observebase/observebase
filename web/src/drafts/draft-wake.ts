const lookAgainMs = 4_000

const waiting = new Set<(id: string | null) => void>()

export function draftFinished(id: string | null): void {
  for (const wake of [...waiting]) wake(id)
}

export function nextLook(id: string, signal: AbortSignal) {
  let stop = () => {}
  const comes = new Promise<void>((resolve) => {
    const wake = (finished: string | null) => {
      if (finished === null || finished === id) resolve()
    }
    const now = () => resolve()
    const timer = setTimeout(now, lookAgainMs)
    waiting.add(wake)
    signal.addEventListener("abort", now)
    stop = () => {
      clearTimeout(timer)
      waiting.delete(wake)
      signal.removeEventListener("abort", now)
    }
  })
  return { comes, stop }
}
