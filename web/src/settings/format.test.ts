import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  dailySpendText,
  domainsText,
  effortName,
  providerName,
  sessionLength,
} from "./format"
import {
  domainDraftError,
  matchText,
  originText,
  removeConsequence,
  type OutboundDomain,
} from "./outbound-domains"
import {
  sectionNotice,
  selectedSection,
  settingsGroups,
  settingsPanel,
} from "./sections"

describe("server settings text", () => {
  it.each([
    [null, "Not set"],
    ["anthropic", "Anthropic"],
    ["openai", "OpenAI-compatible"],
    ["replay", "Replay"],
    ["bedrock", "bedrock"],
  ])("names provider %s as %s", (provider, name) => {
    expect(providerName(provider)).toBe(name)
  })

  it.each([
    [null, "Not used by this provider"],
    ["xhigh", "Extra high"],
    ["medium", "Medium"],
  ])("names effort %s as %s", (effort, name) => {
    expect(effortName(effort)).toBe(name)
  })

  it.each([
    [86400, "1 day"],
    [3 * 86400, "3 days"],
    [3600, "1 hour"],
    [7200, "2 hours"],
    [60, "1 minute"],
    [90 * 60, "90 minutes"],
    [45, "45 seconds"],
    [86400 + 3600 + 60 + 1, "1 day 1 hour 1 minute 1 second"],
    [3600 + 5, "1 hour 5 seconds"],
  ])("writes a session of %i seconds as %s", (seconds, text) => {
    expect(sessionLength(seconds)).toBe(text)
  })

  it.each([
    [
      { any_email_domain: true, allowed_email_domains: ["a.com"] },
      "Any domain",
    ],
    [{ any_email_domain: false, allowed_email_domains: [" ", ""] }, "Not set"],
    [
      {
        any_email_domain: false,
        allowed_email_domains: ["a.com", " a.com", "b.com"],
      },
      "a.com, b.com",
    ],
  ])("writes allowed domains %j as %s", (instance, text) => {
    expect(domainsText(instance)).toBe(text)
  })

  it.each([
    [{ today_cost_usd: null, daily_max_cost_usd: 10 }, null],
    [
      { today_cost_usd: 2, daily_max_cost_usd: null },
      "$2.00 since midnight UTC, no daily limit",
    ],
    [
      { today_cost_usd: 0.001, daily_max_cost_usd: 5 },
      "<$0.01 of $5.00 since midnight UTC",
    ],
  ])("writes daily spend %j as %s", (agent, text) => {
    expect(dailySpendText(agent)).toBe(text)
  })
})

describe("outbound domains", () => {
  it.each([
    ["", null],
    ["  ", null],
    ["example.com", null],
    ["*.example.com", null],
    ["https://example.com", "Enter a domain, not a URL: example.com"],
    [
      "example.com/path",
      "Enter only the domain name, like example.com or *.example.com.",
    ],
    [
      "example.com:443",
      "Enter only the domain name, like example.com or *.example.com.",
    ],
    [
      "me@example.com",
      "Enter only the domain name, like example.com or *.example.com.",
    ],
    ["a b", "Enter only the domain name, like example.com or *.example.com."],
  ])("checks the draft %j", (draft, error) => {
    expect(domainDraftError(draft)).toBe(error)
  })

  it.each([
    ["example.com", "Only example.com"],
    ["*.example.com", "Subdomains of example.com"],
  ])("describes what %s matches", (domain, text) => {
    expect(matchText(domain)).toBe(text)
  })

  function entry(partial: Partial<OutboundDomain>) {
    return fixture(componentSchemas.OutboundDomain, {
      domain: "example.com",
      used_by: [],
      added_at: null,
      added_by: null,
      from_connection: false,
      ...partial,
    })
  }

  it.each([
    [{}, null],
    [
      { added_at: "2026-12-01T00:00:00Z", from_connection: true },
      "Added for a connection or datasource",
    ],
    [{ added_at: "2026-12-01T00:00:00Z" }, "Added"],
    [{ added_at: "2026-12-01T00:00:00Z", added_by: "Ada" }, "Added by Ada"],
  ])("says where %j came from", (partial, text) => {
    expect(originText(entry(partial))).toBe(text)
  })

  it("names every user of a domain that is removed", () => {
    expect(removeConsequence(entry({}))).toBeNull()
    expect(
      removeConsequence(
        entry({
          used_by: [
            { kind: "webhook", name: "Pager" },
            { kind: "grafana_connection", name: "Prod" },
            { kind: "datasource", name: "Loki" },
            { kind: "mcp_source", name: "Docs" },
          ],
        })
      )
    ).toBe(
      "Used by Webhook Pager, Grafana connection Prod, Datasource Loki, MCP source Docs"
    )
  })
})

describe("settings sections", () => {
  const on = { builtin_agent: true, webhooks: true }
  const agentOff = { ...on, builtin_agent: false }

  it("leaves Webhooks out only while webhooks are off, and says so", () => {
    const off = { ...on, webhooks: false }
    const ids = (offers: typeof on) =>
      settingsGroups("admin", offers).flatMap((group) =>
        group.sections.map((section) => section.id)
      )
    expect(ids(on)).toContain("webhooks")
    expect(ids(off)).toEqual(ids(on).filter((id) => id !== "webhooks"))
    expect(sectionNotice("admin", on, "webhooks")).toBeNull()
    expect(sectionNotice("admin", off, "webhooks")).toEqual({
      hash: "webhooks",
      reason: "turned-off",
    })
    expect(sectionNotice("viewer", off, "webhooks")).toEqual({
      hash: "webhooks",
      reason: "admin-only",
    })
  })

  it.each([
    ["", "general"],
    ["about", "about"],
    ["agents-and-models", "agents-and-models"],
    ["grafana", "grafana"],
    ["webhooks", "webhooks"],
    ["nonsense", "general"],
  ])("selects %j as %s for an Admin", (hash, id) => {
    expect(selectedSection(settingsGroups("admin", on), hash).id).toBe(id)
  })

  it.each([
    ["viewer", "", "sign-in"],
    ["viewer", "about", "about"],
    ["viewer", "webhooks", "sign-in"],
    ["editor", "outbound-access", "outbound-access"],
  ] as const)("as %s selects %j as %s", (role, hash, id) => {
    expect(selectedSection(settingsGroups(role, on), hash).id).toBe(id)
  })

  it("shows a member only Sign-in and About this server", () => {
    expect(
      settingsGroups("viewer", on).flatMap((group) =>
        group.sections.map((section) => section.label)
      )
    ).toEqual(["Sign-in", "About this server"])
  })

  it.each([
    ["admin", "", null],
    ["admin", "agents-and-models", null],
    ["admin", "grafana", null],
    ["admin", "gone", { hash: "gone", reason: "unknown" }],
    ["editor", "grafana", { hash: "grafana", reason: "admin-only" }],
    [
      "editor",
      "agents-and-models",
      { hash: "agents-and-models", reason: "admin-only" },
    ],
    ["editor", "outbound-access", null],
    ["viewer", "about", null],
    [
      "viewer",
      "outbound-access",
      { hash: "outbound-access", reason: "admin-only" },
    ],
  ] as const)("as %s notices #%s", (role, hash, notice) => {
    expect(sectionNotice(role, on, hash)).toEqual(notice)
  })

  it("calls Agents and models just Agents for an Admin when the built-in agent is off", () => {
    const sections = settingsGroups("admin", agentOff).flatMap(
      (group) => group.sections
    )
    expect(sections.find((s) => s.id === "agents-and-models")?.label).toBe(
      "Agents"
    )
    expect(sections).toHaveLength(
      settingsGroups("admin", on).flatMap((group) => group.sections).length
    )
  })

  it("still opens Agents and models when the built-in agent is off", () => {
    const groups = settingsGroups("admin", agentOff)
    expect(selectedSection(groups, "agents-and-models").id).toBe(
      "agents-and-models"
    )
    expect(sectionNotice("admin", agentOff, "agents-and-models")).toBeNull()
  })

  it.each([
    ["grafana", { panel: "grafana-add" }, { kind: "grafana-add" }],
    ["about", { panel: "grafana-add" }, null],
    [
      "agents-and-models",
      { panel: "model-provider-add" },
      { kind: "model-provider-add" },
    ],
    ["webhooks", { panel: "webhook-add" }, { kind: "webhook-add" }],
    [
      "webhooks",
      { panel: "webhook-edit", webhook: "w1" },
      { kind: "webhook-edit", webhookId: "w1" },
    ],
    ["webhooks", { panel: "webhook-edit", webhook: "" }, null],
    ["webhooks", { panel: "webhook-edit" }, null],
    ["webhooks", {}, null],
  ] as const)("opens the %s panel for %j", (section, search, panel) => {
    expect(settingsPanel(section, search)).toEqual(panel)
  })
})
