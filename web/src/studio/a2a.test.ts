import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { problemText } from "@/api/errors"

import {
  a2aCreateBody,
  a2aEditForm,
  a2aFormProblems,
  a2aPatchBody,
  a2aProblems,
  a2aSummary,
  blankA2AForm,
  cardMeta,
  endpointHost,
  readCardBody,
  type A2AForm,
} from "./a2a"
import type { CustomAgent } from "./queries"

const stored: NonNullable<CustomAgent["a2a"]> = {
  card_url: "https://incidents.acme.internal/.well-known/agent-card.json",
  binding: "JSONRPC",
  endpoint_url: "https://incidents.acme.internal/a2a",
  skills: [{ id: "triage", name: "Triage an alert", description: "" }],
  auth_kind: "oauth2_client_credentials",
  secret_set: true,
  role: "viewer",
  write_mode: "propose",
  allow_private: false,
  card_fetched_at: "2026-12-10T10:00:00Z",
}

function form(patch: Partial<A2AForm>): A2AForm {
  return { ...blankA2AForm, ...patch }
}

describe("a2aCreateBody", () => {
  it("sends only the credential the chosen sign-in takes", () => {
    expect(
      a2aCreateBody(form({ cardUrl: " https://a.example ", secret: "x" }))
    ).toEqual({
      protocol: "a2a",
      card_url: "https://a.example",
      role: "viewer",
      write_mode: "propose",
      allow_private: false,
    })
    expect(
      a2aCreateBody(
        form({
          cardUrl: "https://a.example",
          authKind: "oauth2_client_credentials",
          secret: "s",
          clientId: " id ",
          writeMode: "direct",
          allowPrivate: true,
        })
      )
    ).toEqual({
      protocol: "a2a",
      card_url: "https://a.example",
      auth_kind: "oauth2_client_credentials",
      secret: "s",
      client_id: "id",
      role: "viewer",
      write_mode: "direct",
      allow_private: true,
    })
    expect(
      a2aCreateBody(
        form({
          cardUrl: "https://a.example",
          authKind: "bearer",
          secret: "t",
          clientId: "ignored",
        })
      )
    ).toMatchObject({ auth_kind: "bearer", secret: "t" })
    expect(
      a2aCreateBody(
        form({ cardUrl: "https://a.example", authKind: "bearer", secret: "t" })
      )
    ).not.toHaveProperty("client_id")
  })
})

describe("a2aFormProblems", () => {
  it("asks for what the server would refuse", () => {
    expect(a2aFormProblems(blankA2AForm)).toEqual({
      cardUrl: "Enter the agent card URL or the agent's base URL.",
    })
    expect(
      a2aFormProblems(
        form({ cardUrl: "https://a.example", authKind: "bearer" })
      )
    ).toEqual({ secret: "Enter the token." })
    expect(
      a2aFormProblems(
        form({
          cardUrl: "https://a.example",
          authKind: "oauth2_client_credentials",
          secret: "s",
        })
      )
    ).toEqual({ clientId: "Enter the client ID." })
    expect(
      a2aFormProblems(
        form({ cardUrl: "https://a.example", authKind: "api_key", secret: "k" })
      )
    ).toEqual({})
  })

  it("keeps a stored secret when an edit leaves the secret empty", () => {
    const edit = a2aEditForm(stored)
    expect(a2aFormProblems(edit, stored)).toEqual({})
    expect(
      a2aFormProblems({ ...edit, authKind: "bearer", clientId: "" }, stored)
    ).toEqual({ secret: "Enter the token." })
  })
})

describe("a2aPatchBody", () => {
  it("sends nothing for an unchanged form", () => {
    expect(a2aPatchBody(a2aEditForm(stored), stored)).toEqual({})
  })

  it("sends a rotated secret alone, so the stored client ID is kept", () => {
    expect(
      a2aPatchBody({ ...a2aEditForm(stored), secret: "new" }, stored)
    ).toEqual({ secret: "new" })
  })

  it("sends the sign-in again when its kind or client ID changes", () => {
    expect(
      a2aPatchBody(
        { ...a2aEditForm(stored), authKind: "bearer", secret: "t" },
        stored
      )
    ).toEqual({ auth_kind: "bearer", secret: "t" })
    expect(
      a2aPatchBody(
        { ...a2aEditForm(stored), clientId: "other", secret: "s" },
        stored
      )
    ).toEqual({ secret: "s", client_id: "other" })
    expect(
      a2aPatchBody({ ...a2aEditForm(stored), authKind: "" }, stored)
    ).toEqual({ auth_kind: "" })
  })

  it("sends the connection fields that changed", () => {
    expect(
      a2aPatchBody(
        {
          ...a2aEditForm(stored),
          cardUrl: "https://other.example",
          role: "editor",
          writeMode: "direct",
          allowPrivate: true,
        },
        stored
      )
    ).toEqual({
      card_url: "https://other.example",
      role: "editor",
      write_mode: "direct",
      allow_private: true,
    })
  })
})

describe("a2aSummary", () => {
  it("names the endpoint's host and what happens to the agent's changes", () => {
    expect(a2aSummary(stored)).toBe("incidents.acme.internal · proposes")
    expect(a2aSummary({ ...stored, write_mode: "direct" })).toBe(
      "incidents.acme.internal · writes directly"
    )
    expect(endpointHost("not a url")).toBe("not a url")
  })
})

describe("cardMeta", () => {
  const card = {
    name: "Incident bot",
    description: "",
    binding: "JSONRPC" as const,
    endpoint_url: "https://incidents.acme.internal/a2a",
    streaming: true,
    skills: [],
  }

  it("names the version, the binding and whether the agent streams", () => {
    expect(cardMeta(card)).toBe("A2A 1.0 · JSON-RPC · streaming")
    expect(cardMeta({ ...card, binding: "HTTP+JSON", streaming: false })).toBe(
      "A2A 1.0 · HTTP+JSON"
    )
  })
})

describe("readCardBody", () => {
  it("sends the trimmed address and whether private ones are allowed", () => {
    expect(
      readCardBody(form({ cardUrl: " https://a.example ", allowPrivate: true }))
    ).toEqual({ card_url: "https://a.example", allow_private: true })
  })
})

describe("a2aProblems", () => {
  it("says in short words why a card cannot be used", () => {
    const text = (code: string) =>
      problemText(new ApiError(422, code, "x"), a2aProblems)
    expect(text("a2a_card_unreachable")).toBe("The card could not be read.")
    expect(text("a2a_card_invalid")).toBe("Not an A2A agent card.")
    expect(text("a2a_no_supported_binding")).toBe(
      "The card has no supported interface."
    )
  })

  it("gives the server's reason for an address it refused", () => {
    const error = new ApiError(
      422,
      "a2a_card_refused",
      "the card address is an IP address; use a domain name, which the outbound domain allowlist can name"
    )
    expect(problemText(error, a2aProblems)).toBe(
      "The card address is an IP address; use a domain name, which the outbound domain allowlist can name."
    )
  })

  it("explains a card the server could not use", () => {
    const error = new ApiError(422, "a2a_secret_needed", "x")
    expect(problemText(error, a2aProblems)).toMatch(/secret again/)
  })
})
