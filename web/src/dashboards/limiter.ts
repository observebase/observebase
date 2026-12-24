type Entry = { start: () => void }

export type Limiter = {
  run<T>(task: () => Promise<T>, signal?: AbortSignal): Promise<T>
  reserve(): () => void
}

export function createLimiter(max: number): Limiter {
  let active = 0
  let reserved = 0
  const queue: Entry[] = []

  function drain() {
    while (active < Math.max(1, max - reserved)) {
      const entry = queue.shift()
      if (!entry) return
      entry.start()
    }
  }

  return {
    run<T>(task: () => Promise<T>, signal?: AbortSignal): Promise<T> {
      return new Promise<T>((resolve, reject) => {
        if (signal?.aborted) {
          reject(abortReason(signal))
          return
        }
        const onAbort = () => {
          const index = queue.indexOf(entry)
          if (index >= 0) queue.splice(index, 1)
          reject(abortReason(signal))
        }
        const entry: Entry = {
          start() {
            signal?.removeEventListener("abort", onAbort)
            active++
            new Promise<T>((done) => done(task()))
              .then(resolve, reject)
              .finally(() => {
                active--
                drain()
              })
          },
        }
        signal?.addEventListener("abort", onAbort, { once: true })
        queue.push(entry)
        drain()
      })
    },
    reserve() {
      reserved++
      let held = true
      return () => {
        if (!held) return
        held = false
        reserved--
        drain()
      }
    },
  }
}

export const panelRequestLimiter = createLimiter(4)

function abortReason(signal: AbortSignal | undefined): Error {
  const reason: unknown = signal?.reason
  return reason instanceof Error
    ? reason
    : new DOMException("This operation was aborted", "AbortError")
}
