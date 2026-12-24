import { describe, expect, it } from "vitest"

import { claudeSnippet, cliSnippet, openCodeSnippet } from "./snippets"

describe("client snippets", () => {
  it("points the CLI at the workspace's address", () => {
    expect(
      cliSnippet("https://observebase.example.com", "/w/payments")
    ).toMatch(
      /^export OBSERVEBASE_SERVER=https:\/\/observebase\.example\.com\/w\/payments\n/
    )
  })

  it("points the CLI at the server without a base", () => {
    expect(cliSnippet("https://observebase.example.com", "")).toMatch(
      /^export OBSERVEBASE_SERVER=https:\/\/observebase\.example\.com\n/
    )
    expect(cliSnippet("https://observebase.example.com")).toMatch(
      /^export OBSERVEBASE_SERVER=https:\/\/observebase\.example\.com\n/
    )
  })

  it("uses the MCP address the workspace's server gives", () => {
    const mcpUrl = "https://observebase.example.com/w/payments/mcp"
    expect(claudeSnippet(mcpUrl)).toContain(` observebase ${mcpUrl} \\`)
    expect(openCodeSnippet(mcpUrl)).toContain(`"url": "${mcpUrl}",`)
  })
})
