import { describe, expect, it } from "bun:test"
import {
  agentSettings,
  claimAnswer,
  defaultMaxTokens,
  finishInput,
  modelSettings,
  reportInput,
  turnMeta,
} from "../src/protocol"

const runId = "11111111-1111-4111-8111-111111111111"

describe("the claim protocol", () => {
  it.each([
    [{ provider: "anthropic" }, "", defaultMaxTokens],
    [{ provider: "openai" }, "", defaultMaxTokens],
    [{ provider: "anthropic", effort: "low", max_tokens: 4096 }, "low", 4096],
  ])("fills model defaults for %j", (raw, effort, maxTokens) => {
    expect(modelSettings.parse(raw)).toMatchObject({
      effort,
      max_tokens: maxTokens,
      request_timeout_seconds: 600,
      idle_timeout_seconds: 180,
      log_provider_errors: false,
    })
  })

  it("treats unreadable agent settings in a claim as none", () => {
    const answer = claimAnswer.parse({
      run: null,
      agent: { grounding: "sometimes" },
    })
    expect(answer.agent).toBeNull()
    expect(agentSettings.parse({})).toMatchObject({
      grounding: "enforce",
      max_model_calls: 0,
      code_mode: false,
    })
  })

  it("refuses fields the server does not know in what the harness sends", () => {
    expect(() =>
      reportInput.parse({ run_id: runId, attempt: 1, note: "x" })
    ).toThrow()
    expect(() => turnMeta.parse({ id: "t", calls: 0, saves: 0 })).toThrow()
    expect(() =>
      finishInput.parse({
        run_id: runId,
        attempt: 1,
        outcome: "failed",
        failure_code: "made_up",
        usage: {},
      })
    ).toThrow()
  })
})
