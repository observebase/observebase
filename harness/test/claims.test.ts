import { afterEach, beforeEach, describe, expect, it, spyOn } from "bun:test"
import { type ClaimOptions, claimLoop, maxReleasesPerRun } from "../src/claims"
import { modelSettings, type ClaimAnswer, ToolError } from "../src/protocol"
import type { ClaimedRun } from "../src/run"
import { FakeClaim, factory } from "./harness"

let logs: string[] = []
let restoreStderr = () => {}

beforeEach(() => {
  logs = []
  const spy = spyOn(process.stderr, "write").mockImplementation((line) => {
    logs.push(String(line))
    return true
  })
  restoreStderr = () => {
    spy.mockRestore()
  }
})

afterEach(() => {
  restoreStderr()
})

const runId = (n: number) =>
  `11111111-1111-4111-8111-${String(n).padStart(12, "0")}`

function offer(n: number, extra: Partial<ClaimAnswer> = {}): ClaimAnswer {
  return {
    run: { id: runId(n), attempt: 1, kind: "build", intent: "", prompt: "" },
    session: { url: "http://127.0.0.1:1/mcp", token: "obt_x" },
    model: modelSettings.parse({ provider: "replay" }),
    ...extra,
  }
}

type Answer = ClaimAnswer | Error

class Claims extends FakeClaim {
  answers: Answer[] = []
  claimed = 0
  stopper = new AbortController()

  override claimRun(): Promise<ClaimAnswer> {
    this.claimed++
    const answer = this.answers.shift()
    if (answer === undefined) {
      this.stopper.abort()
      return Promise.reject(new Error("stopped"))
    }
    return answer instanceof Error
      ? Promise.reject(answer)
      : Promise.resolve(answer)
  }
}

function loop(claims: Claims, slots = 1, options: ClaimOptions = {}) {
  const sleeps: number[] = []
  const ran: ClaimedRun[] = []
  const run =
    options.run ??
    ((_c, claimed) => {
      ran.push(claimed)
      return Promise.resolve()
    })
  const done = claimLoop(claims, slots, factory, claims.stopper.signal, {
    waitSeconds: 0,
    initialBackoffMs: 100,
    maxBackoffMs: 400,
    sleep: (ms) => {
      sleeps.push(ms)
      return Promise.resolve()
    },
    ...options,
    run,
  })
  return { done, sleeps, ran }
}

describe("the claim loop", () => {
  it("runs each offered run with its settings and default agent settings", async () => {
    const claims = new Claims()
    claims.answers = [offer(1), offer(2, { agent: null })]
    const { done, ran } = loop(claims)
    await done
    expect(ran.map((r) => r.run.id)).toEqual([runId(1), runId(2)])
    expect(ran[1]?.agent.grounding).toBe("enforce")
  })

  it("waits as the server asks when there is no run, and backs off doubling on errors up to the ceiling", async () => {
    const claims = new Claims()
    claims.answers = [
      { run: null, retry_after_seconds: 2 },
      { run: null },
      new Error("a"),
      new Error("b"),
      new Error("c"),
      new Error("d"),
      offer(1, { retry_after_seconds: 1 }),
      new Error("e"),
    ]
    const { done, sleeps } = loop(claims)
    await done
    expect(sleeps).toEqual([2000, 100, 200, 400, 400, 1000, 100])
    expect(logs.filter((l) => l.includes("claim_run failed")).length).toBe(5)
  })

  it("releases a run offered without model settings, then fails it after three releases", async () => {
    const claims = new Claims()
    const bare = offer(1, { model: null })
    claims.answers = Array.from({ length: maxReleasesPerRun + 1 }, () => bare)
    const { done, ran } = loop(claims)
    await done
    expect(ran).toEqual([])
    expect(claims.releases).toHaveLength(maxReleasesPerRun)
    expect(claims.finishes).toMatchObject([
      {
        run_id: runId(1),
        outcome: "failed",
        message: "harness received the run without model settings",
      },
    ])
  })

  it("keeps going when releasing or failing a run without settings fails", async () => {
    const claims = new Claims()
    claims.releaseRun = () => Promise.reject(new Error("down"))
    claims.finishRun = () => Promise.reject(new Error("down"))
    const bare = offer(1, { session: null })
    claims.answers = Array.from({ length: maxReleasesPerRun + 1 }, () => bare)
    await loop(claims).done
    expect(
      logs.filter((l) => l.includes("release of a run failed"))
    ).toHaveLength(maxReleasesPerRun)
    expect(logs.some((l) => l.includes("without model settings failed"))).toBe(
      true
    )
  })

  it("never holds more runs than it has slots", async () => {
    const claims = new Claims()
    claims.answers = [offer(1), offer(2), offer(3)]
    const finish: Array<() => void> = []
    let running = 0
    let peak = 0
    const { done } = loop(claims, 2, {
      run: () => {
        running++
        peak = Math.max(peak, running)
        return new Promise<void>((resolve) => {
          finish.push(() => {
            running--
            resolve()
          })
        })
      },
    })
    for (let i = 0; i < 20 && finish.length < 2; i++) {
      await Promise.resolve()
    }
    expect(finish).toHaveLength(2)
    expect(claims.claimed).toBe(2)
    finish.shift()?.()
    for (let i = 0; i < 20 && finish.length < 2; i++) {
      await Promise.resolve()
    }
    expect(claims.claimed).toBe(3)
    for (const f of finish.splice(0)) {
      f()
    }
    for (let i = 0; i < 20 && finish.length < 1; i++) {
      await Promise.resolve()
    }
    for (const f of finish.splice(0)) {
      f()
    }
    await done
    expect(peak).toBe(2)
  })

  it("hands back runs it still holds when it shuts down and counts them", async () => {
    const claims = new Claims()
    claims.answers = [offer(1), offer(2)]
    const handback = { held: 0, released: 0 }
    claims.releaseRun = (input) => {
      claims.releases.push(input)
      return input.run_id === runId(2)
        ? Promise.reject(new ToolError("conflict", "x"))
        : Promise.resolve({ state: "queued" })
    }
    let started = 0
    const { done } = loop(claims, 2, {
      handback,
      run: (_c, _claimed, _f, signal) => {
        if (++started === 2) {
          claims.stopper.abort()
        }
        return new Promise<void>((resolve) => {
          signal.addEventListener("abort", () => {
            resolve()
          })
          if (signal.aborted) {
            resolve()
          }
        })
      },
    })
    await done
    expect(claims.releases.map((r) => r.run_id).sort()).toEqual([
      runId(1),
      runId(2),
    ])
    expect(handback).toEqual({ held: 1, released: 1 })
  })

  it("logs a crashed run and keeps claiming", async () => {
    const claims = new Claims()
    claims.answers = [offer(1), offer(2)]
    const seen: string[] = []
    await loop(claims, 1, {
      run: (_c, claimed) => {
        seen.push(claimed.run.id)
        return Promise.reject(new TypeError("boom"))
      },
    }).done
    expect(seen).toEqual([runId(1), runId(2)])
    expect(logs.filter((l) => l.includes("run loop crashed"))).toHaveLength(2)
  })

  it("stops its own backoff wait when it shuts down", async () => {
    const claims = new Claims()
    claims.answers = [new Error("down")]
    claims.claimRun = () => {
      claims.claimed++
      setImmediate(() => {
        claims.stopper.abort()
      })
      return Promise.reject(new Error("down"))
    }
    await claimLoop(claims, 1, factory, claims.stopper.signal, {
      initialBackoffMs: 60_000,
    })
    expect(claims.claimed).toBe(1)
  })

  it("claims nothing once stopped", async () => {
    const claims = new Claims()
    claims.stopper.abort()
    await loop(claims).done
    expect(claims.claimed).toBe(0)
  })
})
