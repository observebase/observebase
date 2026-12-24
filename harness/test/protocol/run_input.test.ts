import { describe, expect, it } from "bun:test"
import { readdirSync } from "node:fs"
import { join } from "node:path"
import { type RunInput, runInput } from "../../src/protocol"

const dir = join(
  import.meta.dir,
  "..",
  "..",
  "..",
  "spec",
  "examples",
  "run_input"
)
const files = readdirSync(dir).filter((f) => f.endsWith(".json"))

async function golden(file: string): Promise<RunInput> {
  return runInput.parse(await Bun.file(join(dir, file)).json())
}

describe("run_input.v1", () => {
  it("has goldens to parse", () => {
    expect(files.length).toBeGreaterThan(0)
  })

  it.each(files)("parses the golden %s", async (file) => {
    const parsed = await golden(file)
    expect(parsed.version).toBe("run_input.v1")
  })

  it.each(files)("keeps every field of %s", async (file) => {
    const raw: unknown = await Bun.file(join(dir, file)).json()
    expect(await golden(file)).toEqual(raw as RunInput)
  })

  it("refuses another version", async () => {
    const raw = (await Bun.file(join(dir, files[0] ?? "")).json()) as object
    expect(
      runInput.safeParse({ ...raw, version: "run_input.v2" }).success
    ).toBe(false)
  })

  it("refuses a message kind the server never sends", async () => {
    const raw = (await Bun.file(join(dir, "home-inline-ask.json")).json()) as {
      layers: { chat: { messages: { kind: string }[] } }
    }
    const first = raw.layers.chat.messages[0]
    if (first !== undefined) {
      first.kind = "tweet"
    }
    expect(runInput.safeParse(raw).success).toBe(false)
  })

  it("refuses a run input without its finish", async () => {
    const raw = (await Bun.file(join(dir, files[0] ?? "")).json()) as Record<
      string,
      unknown
    >
    delete raw["finish"]
    expect(runInput.safeParse(raw).success).toBe(false)
  })
})
