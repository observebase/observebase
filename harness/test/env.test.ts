import { describe, expect, it } from "bun:test"
import { maxSlots, mcpUrl, parseEnv } from "../src/env"

const base = { HARNESS_SERVER_URL: "http://server:8080", HARNESS_TOKEN: "t" }

describe("parseEnv", () => {
  it("reads the server, the token, the slots and the log level", () => {
    expect(
      parseEnv({
        HARNESS_SERVER_URL: " https://observebase.example/base/ ",
        HARNESS_TOKEN: " tok ",
        HARNESS_SLOTS: "4",
        HARNESS_LOG_LEVEL: "DEBUG",
      })
    ).toEqual({
      ok: true,
      env: {
        serverUrl: new URL("https://observebase.example/base/"),
        token: "tok",
        slots: 4,
        logLevel: "debug",
      },
    })
  })

  it("reads the outbound proxy and what bypasses it", () => {
    const result = parseEnv({
      ...base,
      HARNESS_OUTBOUND_PROXY: "http://u:p@proxy.corp:3128",
      HARNESS_OUTBOUND_PROXY_BYPASS: "private,*.example.com",
    })
    const proxy = result.ok ? result.env.proxy : undefined
    expect(proxy?.url).toBe("http://u:p@proxy.corp:3128")
    const address = { address: "8.8.8.8", family: 4 }
    expect(proxy?.bypasses("llm.example.com", address)).toBe(true)
    expect(proxy?.bypasses("llm.test", address)).toBe(false)
  })

  it("defaults to one slot and the info level", () => {
    expect(parseEnv({ ...base, HARNESS_LOG_LEVEL: "loud" })).toMatchObject({
      ok: true,
      env: { slots: 1, logLevel: "info" },
    })
  })

  it.each([
    [{}, "HARNESS_SERVER_URL is not set"],
    [{ HARNESS_SERVER_URL: "ftp://x" }, "not an http or https URL"],
    [{ HARNESS_SERVER_URL: "not a url" }, "not an http or https URL"],
    [
      { HARNESS_SERVER_URL: "http://x", HARNESS_TOKEN: " " },
      "HARNESS_TOKEN is not set",
    ],
    [{ ...base, HARNESS_SLOTS: "0" }, `from 1 to ${maxSlots}`],
    [{ ...base, HARNESS_SLOTS: "65" }, `from 1 to ${maxSlots}`],
    [{ ...base, HARNESS_SLOTS: "2.5" }, `from 1 to ${maxSlots}`],
    [{ ...base, HARNESS_SLOTS: "-1" }, `from 1 to ${maxSlots}`],
  ])("refuses %j", (source, message) => {
    const result = parseEnv(source)
    expect(result.ok).toBe(false)
    expect(result.ok ? "" : result.message).toContain(message)
  })
})

describe("mcpUrl", () => {
  it.each([
    ["http://server:8080", "http://server:8080/mcp"],
    ["http://server:8080/", "http://server:8080/mcp"],
    [
      "https://observebase.example/base//",
      "https://observebase.example/base/mcp",
    ],
  ])("puts the MCP endpoint under %s", (server, want) => {
    expect(mcpUrl(new URL(server)).href).toBe(want)
  })
})
