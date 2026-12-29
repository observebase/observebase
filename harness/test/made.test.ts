import { describe, expect, it } from "bun:test"
import { madeAnswer, madeBy, maxMadeLines } from "../src/made"
import type { ToolResult, ToolSpec } from "../src/session/types"

const specs: ToolSpec[] = [
  {
    name: "create_observation",
    description: "",
    inputSchema: {},
    readOnly: false,
  },
  { name: "add_label", description: "", inputSchema: {}, readOnly: false },
  { name: "save_answer", description: "", inputSchema: {}, readOnly: false },
  { name: "react", description: "", inputSchema: {}, readOnly: false },
  { name: "list_metrics", description: "", inputSchema: {}, readOnly: true },
  { name: "unmarked", description: "", inputSchema: {} },
]

function ok(content: string, isError = false): ToolResult {
  return { callId: "", content, isError, prunable: false }
}

describe("madeBy", () => {
  it("keeps only successful writes, with their title or name and URL", () => {
    const calls = [
      [
        "create_observation",
        '{"title":" Checkout "}',
        '{"url":"/o/1"}\n\n<note>n</note>',
      ],
      ["add_label", '{"name":"sev1"}', "not json"],
      ["create_observation", "[]", '{"url":" "}', true],
      ["save_answer", "{}", "{}"],
      ["react", '{"emoji":"👀"}', '{"message_id":"m"}'],
      ["list_metrics", "{}", "{}"],
      ["unmarked", "{}", "{}"],
      ["unknown", "{}", "{}"],
    ] as const
    expect(
      madeBy(
        specs,
        calls.map(([name, input], i) => ({ id: String(i), name, input })),
        calls.map(([, , content, isError]) => ok(content, isError === true))
      )
    ).toEqual([
      { tool: "create_observation", title: "Checkout", url: "/o/1" },
      { tool: "add_label", title: "sev1", url: "" },
    ])
  })

  it("skips a call without a result", () => {
    expect(
      madeBy(specs, [{ id: "a", name: "add_label", input: "{}" }], [])
    ).toEqual([])
  })
})

describe("madeAnswer", () => {
  it("says that the work runs in threads when it only started threads", () => {
    expect(madeAnswer([{ tool: "start_threads", title: "", url: "" }])).toBe(
      "The work is running in threads. Each result comes here when its thread ends."
    )
  })

  it("answers with the reply the agent gave when it started threads", () => {
    const threads: ToolSpec = {
      name: "start_threads",
      description: "",
      inputSchema: {},
      readOnly: false,
    }
    const made = madeBy(
      [threads],
      [{ id: "a", name: "start_threads", input: '{"message":"Two threads."}' }],
      [ok("{}")]
    )
    expect(madeAnswer(made)).toBe("Two threads.")
  })

  it("links what has a title and URL and escapes brackets in titles", () => {
    expect(
      madeAnswer([
        { tool: "create_observation", title: "a [b]", url: "/o/1" },
        { tool: "add_label", title: "sev1", url: "" },
        { tool: "pin_observation", title: "", url: "/o/2" },
        { tool: "x", title: "", url: "" },
      ])
    ).toBe(
      [
        "Done. This run made what you asked for:",
        "",
        "- Create observation: [a \\[b\\]](/o/1)",
        "- Add label: sev1",
        "- Pin observation: /o/2",
        "- X",
      ].join("\n")
    )
  })

  it(`lists at most ${maxMadeLines} and counts the rest`, () => {
    const made = Array.from({ length: maxMadeLines + 3 }, (_, i) => ({
      tool: "add_label",
      title: `l${i}`,
      url: "",
    }))
    const lines = madeAnswer(made).split("\n")
    expect(lines).toHaveLength(2 + maxMadeLines + 1)
    expect(lines.at(-1)).toBe("- and 3 more")
  })
})
