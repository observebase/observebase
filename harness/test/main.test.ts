import { describe, expect, it } from "bun:test"
import { join } from "node:path"

const main = join(import.meta.dir, "..", "src", "main.ts")

function run(args: string[], env: Record<string, string> = {}) {
  const child = Bun.spawnSync(["bun", main, ...args], {
    env: { PATH: process.env["PATH"] ?? "", ...env },
    stdout: "pipe",
    stderr: "pipe",
  })
  return {
    code: child.exitCode,
    stdout: child.stdout.toString(),
    stderr: child.stderr.toString(),
  }
}

describe("the harness process", () => {
  it("prints its version", () => {
    expect(run(["--version"])).toEqual({ code: 0, stdout: "dev\n", stderr: "" })
  })

  it("exits 2 naming the setting that is missing", () => {
    expect(run([])).toEqual({
      code: 2,
      stdout: "",
      stderr: "harness: HARNESS_SERVER_URL is not set\n",
    })
  })
})
