import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { ApiError } from "@/api/errors"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { pageOf } from "@/test/paged"
import { ada, problem, renderApp, type Routes } from "@/test/web-app"

import {
  inputOf,
  mailServerBody,
  mailServerProblems,
  mailServerProblemText,
  notificationErrorText,
  type MailServerInput,
  type MailServerProblems,
} from "./mail-server"

const server = fixture(componentSchemas.MailServer, {
  host: "smtp.example.com",
  port: 587,
  security: "starttls",
  username: "ops",
  password_set: true,
  from_address: "alerts@example.com",
  allow_private: false,
  updated_by: "Ada",
  updated_at: "2026-12-04T11:00:00Z",
})

function notification(
  overrides: Partial<
    ReturnType<typeof componentSchemas.Notification.parse>
  > = {}
) {
  return fixture(componentSchemas.Notification, {
    id: "n1",
    user: { id: ada.id, name: "Ada", email: "ada@example.com" },
    channel: "email",
    kind: "test",
    state: "sent",
    attempts: 1,
    next_attempt_at: null,
    error_code: null,
    status_code: null,
    created_at: "2026-12-04T11:00:00Z",
    finished_at: "2026-12-04T11:00:01Z",
    ...overrides,
  })
}

function page(mailServer: typeof server | null, routes: Routes = {}) {
  return renderApp("/settings#notifications", {
    routes: {
      "GET /mail-server": { mail_server: mailServer, secret_key_set: true },
      "GET /notifications": pageOf("notifications", []),
      ...routes,
    },
  })
}

describe("mail server problems", () => {
  const valid: MailServerInput = { ...inputOf(server), password: "" }

  it("keeps the stored password while the server stays the same", () => {
    expect(mailServerProblems(server, valid)).toEqual({})
    expect(mailServerBody(valid)).toEqual({
      host: "smtp.example.com",
      port: 587,
      security: "starttls",
      username: "ops",
      from_address: "alerts@example.com",
      allow_private: false,
    })
  })

  const again =
    "Enter the password again, because the sign-in or the server changed."
  it.each([
    [{ host: "" }, "host", "Enter the mail server's domain name."],
    [
      { host: "smtp://x" },
      "host",
      "Enter only a full domain name, like smtp.example.com.",
    ],
    [{ port: "0" }, "port", "Enter a port from 1 to 65535."],
    [{ port: "5x" }, "port", "Enter a port from 1 to 65535."],
    [
      { from: "nobody" },
      "from",
      "Enter an email address, like alerts@example.com.",
    ],
    [
      { username: "", password: "x" },
      "username",
      "Enter the username of this password.",
    ],
    [{ host: "other.example.com" }, "password", again],
    [{ port: "2525" }, "password", again],
    [{ security: "tls" }, "password", again],
    [{ username: "root" }, "password", again],
    [{ allowPrivate: true }, "password", again],
  ] satisfies [Partial<MailServerInput>, keyof MailServerProblems, string][])(
    "refuses %j",
    (change, field, text) => {
      expect(mailServerProblems(server, { ...valid, ...change })[field]).toBe(
        text
      )
    }
  )

  it("sends no sign-in over an unencrypted connection", () => {
    const open = { ...valid, security: "none" as const, password: "secret" }
    expect(mailServerProblems(server, open)).toEqual({})
    expect(mailServerBody(open)).not.toHaveProperty("username")
    expect(mailServerBody(open)).not.toHaveProperty("password")
  })

  it("explains why a notification did not arrive", () => {
    expect(notificationErrorText("recipient_refused", 550)).toBe(
      "The mail server refused the recipient (550)"
    )
    expect(notificationErrorText("new_code", null)).toBe("new_code")
  })

  it.each([
    "secret_key_missing",
    "private_address_refused",
    "mail_server_changed",
    "mail_server_missing",
    "nobody_to_notify",
  ])("has its own words for %s", (code) => {
    const error = new ApiError(409, code, "raw text")
    expect(mailServerProblemText(error)).not.toBe("raw text")
  })
})

describe("the notifications section", () => {
  it("saves a mail server and forgets the password", async () => {
    const { user, calls } = page(null, { "PUT /mail-server": server })
    await user.type(await screen.findByLabelText("Server"), "smtp.example.com")
    await user.type(screen.getByLabelText("Username"), "ops")
    await user.type(screen.getByLabelText("Send from"), "alerts@example.com")
    await user.click(screen.getByRole("button", { name: "Save" }))
    expect(screen.getByText("Enter the password.")).toBeInTheDocument()
    await waitFor(() => {
      expect(screen.getByLabelText("Password")).toHaveFocus()
    })
    expect(calls("PUT", "/mail-server")).toHaveLength(0)
    await user.type(screen.getByLabelText("Password"), "hunter2")
    await user.click(screen.getByRole("button", { name: "Save" }))
    await waitFor(() => {
      expect(screen.getByLabelText("Password")).toHaveValue("")
    })
    expect(calls("PUT", "/mail-server")[0]?.body).toEqual({
      host: "smtp.example.com",
      port: 587,
      security: "starttls",
      username: "ops",
      password: "hunter2",
      from_address: "alerts@example.com",
      allow_private: false,
    })
  })

  it("offers to allow a refused domain", async () => {
    const { user, calls } = page(server, {
      "PUT /mail-server": problem(403, "outbound_domain_not_allowed"),
      "POST /outbound-domains": fixture(componentSchemas.OutboundDomain, {
        domain: "smtp.example.com",
      }),
    })
    await user.click(await screen.findByRole("button", { name: "Save" }))
    await user.click(
      await screen.findByRole("button", { name: "Allow smtp.example.com" })
    )
    await waitFor(() => {
      expect(calls("POST", "/outbound-domains")[0]?.body).toEqual({
        domain: "smtp.example.com",
      })
    })
  })

  it("shows a refused save and removes the server", async () => {
    const { user, calls } = page(server, {
      "PUT /mail-server": problem(409, "secret_key_missing"),
      "DELETE /mail-server": new Response(null, { status: 204 }),
    })
    await user.click(await screen.findByRole("button", { name: "Save" }))
    expect(
      await screen.findByText(
        "Set OBSERVEBASE_SECRET_KEY on the server and restart."
      )
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Remove mail server" }))
    const dialog = await screen.findByRole("alertdialog")
    expect(calls("DELETE", "/mail-server")).toHaveLength(0)
    await user.click(
      within(dialog).getByRole("button", { name: "Remove mail server" })
    )
    await waitFor(() => {
      expect(screen.getByLabelText("Server")).toHaveValue("")
    })
    expect(calls("DELETE", "/mail-server")).toHaveLength(1)
  })

  it("sends a test to the reader and lists what became of each", async () => {
    const { user, calls } = page(server, {
      "GET /notifications": pageOf("notifications", [
        notification(),
        notification({
          id: "n2",
          state: "failed",
          error_code: "recipient_refused",
          status_code: 550,
        }),
        notification({
          id: "n3",
          state: "waiting",
          error_code: "unreachable",
          next_attempt_at: "2026-12-04T12:00:00Z",
          finished_at: null,
        }),
      ]),
      "POST /notifications/test": Response.json({ count: 1 }, { status: 202 }),
    })
    const list = await screen.findByRole("list", {
      name: "Recent notifications",
    })
    expect(within(list).getByText("Sent")).toBeInTheDocument()
    expect(within(list).getByText("Retrying")).toBeInTheDocument()
    expect(
      within(list).getByText("The mail server refused the recipient (550)")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Send me a test" }))
    await waitFor(() => {
      expect(calls("POST", "/notifications/test")[0]?.body).toEqual({
        user_id: ada.id,
      })
    })
  })

  it("offers no test without a mail server", async () => {
    page(null)
    expect(
      await screen.findByText("No notifications in the last 7 days.")
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Send me a test" })
    ).not.toBeInTheDocument()
  })
})
