import { screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"
import { renderPage, type Routes } from "@/test/web-app"

import { RequestCommentAccess } from "./request-comment-access"
import {
  noteProblem,
  outcomeOf,
  outcomeText,
  requestedAtOf,
} from "./request-access"

function refused(code: string, requestedAt?: string) {
  return Response.json(
    {
      error: "Refused",
      code,
      ...(requestedAt === undefined ? {} : { requested_at: requestedAt }),
    },
    { status: 409 }
  )
}

function renderRequest(routes: Routes = {}) {
  return renderPage(
    <RequestCommentAccess object={{ kind: "observation", id: "o1" }} />,
    { routes }
  )
}

async function compose(user: ReturnType<typeof renderRequest>["user"]) {
  await user.click(
    await screen.findByRole("button", { name: "Request comment access" })
  )
  return screen.getByRole("textbox", {
    name: "Note for the users who can grant access (optional)",
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("request access rules", () => {
  it.each([
    ["", null],
    ["Please", null],
    ["two\nlines", "Keep the note to one line."],
    ["carriage\rreturn", "Keep the note to one line."],
    ["😀".repeat(200), null],
    ["😀".repeat(201), "Keep the note to 200 characters."],
    [` ${"a".repeat(200)} `, null],
  ])("checks the note %#", (note, problem) => {
    expect(noteProblem(note)).toBe(problem)
  })

  it.each([
    [new ApiError(409, "request_open", "x"), "open"],
    [new ApiError(409, "already_can_comment", "x"), "can_comment"],
    [new ApiError(500, "internal", "x"), "failed"],
    [new Error("boom"), "failed"],
  ] as const)("reads the outcome of %s", (error, outcome) => {
    expect(outcomeOf(error)).toBe(outcome)
  })

  it("reads when an open request was made", () => {
    expect(
      requestedAtOf(
        new ApiError(
          409,
          "request_open",
          "x",
          [],
          undefined,
          undefined,
          undefined,
          [],
          "2026-12-01T00:00:00Z"
        )
      )
    ).toBe("2026-12-01T00:00:00Z")
    expect(requestedAtOf(new Error("x"))).toBeUndefined()
  })

  it.each([
    ["sent", undefined, /^Request sent\./],
    ["open", undefined, /^You already asked for comment access here/],
    [
      "open",
      "2026-12-04T11:55:00Z",
      /^You asked for comment access here 5 min ago, and the request is still open\.$/,
    ],
    ["can_comment", undefined, /^You can already comment here\./],
    ["failed", undefined, /^The request was not sent\.$/],
  ] as const)("words the %s outcome", (outcome, at, text) => {
    expect(
      outcomeText(outcome, at, Date.parse("2026-12-04T12:00:00Z"))
    ).toMatch(text)
  })
})

describe("RequestCommentAccess", () => {
  it("sends the request with a trimmed note", async () => {
    const { user, calls } = renderRequest({
      "POST /access-requests": { id: "a1" },
    })
    const note = await compose(user)
    await user.type(note, "  On call this week  ")
    await user.click(screen.getByRole("button", { name: "Send request" }))
    expect(await screen.findByRole("status")).toHaveTextContent(
      /^Request sent\./
    )
    expect(calls("POST", "/access-requests")[0]?.body).toEqual({
      object: { kind: "observation", id: "o1" },
      note: "On call this week",
    })
  })

  it("leaves out an empty note", async () => {
    const { user, calls } = renderRequest({
      "POST /access-requests": { id: "a1" },
    })
    await compose(user)
    await user.click(screen.getByRole("button", { name: "Send request" }))
    await screen.findByRole("status")
    expect(calls("POST", "/access-requests")[0]?.body).toEqual({
      object: { kind: "observation", id: "o1" },
    })
  })

  it("says when a request is already open", async () => {
    const { user } = renderRequest({
      "POST /access-requests": refused("request_open", "2020-01-01T00:00:00Z"),
    })
    await compose(user)
    await user.click(screen.getByRole("button", { name: "Send request" }))
    expect(await screen.findByRole("status")).toHaveTextContent(
      /^You asked for comment access here .*, and the request is still open\.$/
    )
  })

  it("says when the user can already comment", async () => {
    const { user } = renderRequest({
      "POST /access-requests": refused("already_can_comment"),
    })
    await compose(user)
    await user.click(screen.getByRole("button", { name: "Send request" }))
    expect(await screen.findByRole("status")).toHaveTextContent(
      "You can already comment here. Reload the page to start."
    )
  })

  it("asks to try again when the request fails and resets on cancel", async () => {
    const { user } = renderRequest({
      "POST /access-requests": Response.json(
        { error: "Down", code: "internal" },
        { status: 500 }
      ),
    })
    await compose(user)
    await user.click(screen.getByRole("button", { name: "Send request" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "The request was not sent. Try again."
    )
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    expect(
      screen.getByRole("button", { name: "Request comment access" })
    ).toBeInTheDocument()
  })
})
