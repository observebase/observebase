import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { accountChanges } from "./account-changes"
import {
  accountWithoutKey,
  emptyKeyPanel,
  reduceKeyPanel,
  type KeyPanelState,
} from "./create-key-state"
import { deleteAccountText, liveKeyCounts } from "./delete-account"
import {
  accountNameError,
  canRenameKey,
  canRevokeKey,
  expiresAtFor,
  expiryState,
  keyNameError,
  sortKeys,
} from "./key-status"
import type { ServiceAccountKey } from "./queries"
import { claudeSnippet, cliSnippet, openCodeSnippet } from "./snippets"

const now = Date.UTC(2026, 5, 1)
const day = 86_400_000
const key = (patch: Partial<ServiceAccountKey>) =>
  fixture(componentSchemas.ServiceAccountKey, {
    id: "k",
    service_account_id: "a",
    state: "active",
    ...patch,
  })
const account = fixture(componentSchemas.ServiceAccount, {
  id: "a1",
  name: "ci-bot",
  role: "editor",
})

describe("canRevokeKey", () => {
  it.each([
    ["active", false, true],
    ["expiring", false, true],
    ["expired", false, false],
    ["revoked", false, false],
    ["active", true, false],
  ] as const)(
    "a %s key of an account provisioned %s can be revoked: %s",
    (state, provisioned, revocable) => {
      expect(canRevokeKey({ state }, { provisioned })).toBe(revocable)
    }
  )
})

describe("canRenameKey", () => {
  it.each([
    ["active", false, true],
    ["expiring", false, true],
    ["expired", false, true],
    ["revoked", false, false],
    ["active", true, false],
  ] as const)(
    "a %s key of an account provisioned %s can be renamed: %s",
    (state, provisioned, renamable) => {
      expect(canRenameKey({ state }, { provisioned })).toBe(renamable)
    }
  )
})

describe("expiryState", () => {
  it.each([
    [
      { state: "revoked", expires_at: null },
      { tone: "critical", text: "Revoked" },
    ],
    [
      { state: "expired", expires_at: null },
      { tone: "critical", text: "Expired" },
    ],
    [
      { state: "active", expires_at: null },
      { tone: "ok", text: "Never expires" },
    ],
    [
      {
        state: "expiring",
        expires_at: new Date(now + 1.2 * day).toISOString(),
      },
      { tone: "warning", text: "Tomorrow" },
    ],
    [
      { state: "active", expires_at: new Date(now + 30 * day).toISOString() },
      { tone: "ok", text: "In 30 days" },
    ],
    [
      {
        state: "expiring",
        expires_at: new Date(now + 3 * 3_600_000).toISOString(),
      },
      { tone: "warning", text: "In 3 h" },
    ],
    [
      { state: "active", expires_at: new Date(now + 800 * day).toISOString() },
      { tone: "ok", text: "In 2 years" },
    ],
  ] as const)("shows %j as %j", (patch, state) => {
    expect(expiryState(patch, now)).toEqual(state)
  })
})

describe("sortKeys", () => {
  it("lists working keys first, newest first within a state", () => {
    const keys = [
      key({
        id: "revoked",
        state: "revoked",
        created_at: "2026-03-01T00:00:00Z",
      }),
      key({ id: "old", created_at: "2026-01-01T00:00:00Z" }),
      key({
        id: "expired",
        state: "expired",
        created_at: "2026-04-01T00:00:00Z",
      }),
      key({ id: "new", state: "expiring", created_at: "2026-02-01T00:00:00Z" }),
    ]
    expect(sortKeys(keys).map((item) => item.id)).toEqual([
      "new",
      "old",
      "expired",
      "revoked",
    ])
  })
})

describe("expiresAtFor", () => {
  it.each([
    ["30d", new Date(now + 30 * day).toISOString()],
    ["365d", new Date(now + 365 * day).toISOString()],
    ["never", null],
  ] as const)("expires a %s key at %j", (value, at) => {
    expect(expiresAtFor(value, now)).toBe(at)
  })
})

describe("names", () => {
  it.each([
    ["", "Enter a key name."],
    ["   ", "Enter a key name."],
    ["x".repeat(65), "Use at most 64 characters."],
    ["laptop", null],
  ])("checks the key name %j", (name, error) => {
    expect(keyNameError(name)).toBe(error)
  })

  it.each([
    ["", "Enter a name."],
    [
      "CI",
      "Use up to 63 lowercase letters, digits or dashes, starting with a letter or digit.",
    ],
    [
      "-ci",
      "Use up to 63 lowercase letters, digits or dashes, starting with a letter or digit.",
    ],
    ["ci-bot-2", null],
  ])("checks the account name %j", (name, error) => {
    expect(accountNameError(name)).toBe(error)
  })
})

describe("accountChanges", () => {
  it.each([
    [{ role: "editor", takesRuns: false, takesA2ATasks: false }, null],
    [
      { role: "viewer", takesRuns: false, takesA2ATasks: false },
      { role: "viewer" },
    ],
    [
      { role: "editor", takesRuns: true, takesA2ATasks: false },
      { takes_runs: true },
    ],
    [
      { role: "editor", takesRuns: false, takesA2ATasks: true },
      { takes_a2a_tasks: true },
    ],
  ] as const)("changes an editor account to %j with %j", (wanted, changes) => {
    expect(
      accountChanges(
        { role: "editor", takes_runs: false, takes_a2a_tasks: false },
        wanted
      )
    ).toEqual(changes)
  })
})

describe("deleting an account", () => {
  it("counts the working keys of each account", () => {
    const counts = liveKeyCounts([
      { service_account_id: "a", state: "active" },
      { service_account_id: "a", state: "expiring" },
      { service_account_id: "a", state: "revoked" },
      { service_account_id: "b", state: "expired" },
    ])
    expect([...counts]).toEqual([["a", 2]])
  })

  it.each([
    [0, null],
    [1, "Removes 1 key"],
    [3, "Removes 3 keys"],
  ])("describes deleting an account with %i working keys", (count, text) => {
    expect(deleteAccountText(count)).toBe(text)
  })
})

describe("snippets", () => {
  it("reference OBSERVEBASE_TOKEN and never a key", () => {
    expect(claudeSnippet("https://o.example.com/mcp")).toContain(
      "Bearer ${OBSERVEBASE_TOKEN}"
    )
    expect(claudeSnippet("https://o.example.com/mcp")).toContain(
      "observebase https://o.example.com/mcp"
    )
    expect(openCodeSnippet("https://o.example.com/mcp")).toContain(
      '"Authorization": "Bearer {env:OBSERVEBASE_TOKEN}"'
    )
    expect(cliSnippet("https://o.example.com")).toBe(
      'export OBSERVEBASE_SERVER=https://o.example.com\nobserve "checkout health by pod, last 6h"'
    )
  })
})

describe("reduceKeyPanel", () => {
  const run = (
    events: Parameters<typeof reduceKeyPanel>[1][],
    from: KeyPanelState = emptyKeyPanel
  ) => events.reduce(reduceKeyPanel, from)

  it("edits the form until it is submitted", () => {
    const state = run([
      { type: "key_named", name: "laptop" },
      { type: "account_named", name: "ci" },
      { type: "role_chosen", role: "viewer" },
      { type: "takes_runs_chosen", takesRuns: true },
      { type: "takes_a2a_chosen", takesA2ATasks: true },
      { type: "expiry_chosen", expiry: "never" },
      { type: "submit_refused" },
    ])
    expect(state).toMatchObject({
      keyName: "laptop",
      newAccountName: "ci",
      roleChoice: "viewer",
      takesRunsChoice: true,
      takesA2AChoice: true,
      expiry: "never",
      submitted: true,
      step: { phase: "form", problem: null },
    })
  })

  it("resets the role and runs choice when the account changes", () => {
    const state = run([
      { type: "role_chosen", role: "viewer" },
      { type: "account_chosen", choice: "a1" },
    ])
    expect(state).toMatchObject({
      accountChoice: "a1",
      roleChoice: null,
      takesRunsChoice: null,
    })
  })

  it("ignores edits while creating and issues the key", () => {
    const state = run([
      { type: "submit_started" },
      { type: "key_named", name: "ignored" },
      { type: "account_created", account },
      { type: "account_updated", account: { ...account, takes_runs: true } },
      { type: "account_updated", account: { ...account, id: "other" } },
      {
        type: "key_issued",
        token: "obk_abc",
        accountName: "ci-bot",
        role: "editor",
      },
      { type: "key_named", name: "after" },
    ])
    expect(state.keyName).toBe("")
    expect(state.createdAccount?.takes_runs).toBe(true)
    expect(state.step).toEqual({
      phase: "issued",
      token: "obk_abc",
      accountName: "ci-bot",
      role: "editor",
    })
  })

  it("keeps a created account without a key as partly done, until another account is chosen", () => {
    const partly = run([
      { type: "submit_started" },
      { type: "account_created", account },
      { type: "failed", problem: "Key refused." },
    ])
    expect(partly.step).toEqual({
      phase: "partly_done",
      problem: "Key refused.",
    })
    expect(accountWithoutKey(partly)).toBe(account)
    expect(
      run([{ type: "account_chosen", choice: "a1" }], partly).step.phase
    ).toBe("partly_done")
    const moved = run([{ type: "account_chosen", choice: "other" }], partly)
    expect(moved.step).toEqual({ phase: "form", problem: "Key refused." })
    expect(accountWithoutKey(moved)).toBeNull()
  })

  it("returns to the form when nothing was created", () => {
    const state = run([
      { type: "submit_started" },
      { type: "failed", problem: "No." },
    ])
    expect(state.step).toEqual({ phase: "form", problem: "No." })
  })
})
