import { afterEach, describe, expect, it, spyOn } from "bun:test"
import { configureLog, createLogger, log, parseLevel } from "../src/log"

afterEach(() => {
  configureLog("info")
})

describe("the logger", () => {
  it("writes one JSON line with scalar fields, never overriding its own keys", () => {
    const lines: string[] = []
    const logger = createLogger(
      (line) => lines.push(line),
      "info",
      () => new Date(0)
    )
    logger("warn", "something", {
      run_id: "r",
      calls: 2,
      ok: true,
      level: "debug",
      msg: "x",
      time: "y",
      component: "z",
      truncated: true,
    })
    expect(lines.map((l) => JSON.parse(l) as unknown)).toEqual([
      {
        time: "1970-01-01T00:00:00.000Z",
        level: "warn",
        msg: "something",
        run_id: "r",
        calls: 2,
        ok: true,
      },
    ])
  })

  it.each([
    ["debug", ["debug", "info", "warn", "error"]],
    ["warn", ["warn", "error"]],
    ["error", ["error"]],
  ] as const)("at %s writes %j", (threshold, written) => {
    const lines: string[] = []
    const logger = createLogger((line) => lines.push(line), threshold)
    for (const level of ["debug", "info", "warn", "error"] as const) {
      logger(level, level)
    }
    expect(
      lines.map((l) => (JSON.parse(l) as { level: string }).level)
    ).toEqual([...written])
  })

  it.each([
    [" Warn ", "warn"],
    ["ERROR", "error"],
    ["verbose", undefined],
    [undefined, undefined],
  ])("parses the level %p as %p", (text, level) => {
    expect<string | undefined>(parseLevel(text)).toBe(level)
  })

  it("writes the process log to stderr at the configured level", () => {
    const written: string[] = []
    const stderr = spyOn(process.stderr, "write").mockImplementation((line) => {
      written.push(String(line))
      return true
    })
    try {
      configureLog("warn")
      log("info", "hidden")
      log("error", "shown", { n: 1 })
    } finally {
      stderr.mockRestore()
    }
    expect(written).toHaveLength(1)
    expect(written[0]).toEndWith("\n")
    expect(JSON.parse(written[0] ?? "")).toMatchObject({ msg: "shown", n: 1 })
  })
})
