import { ApiError, loadProblemText } from "@/api/errors"

import type { MailServer, MailServerBody } from "./queries"

export type MailServerInput = {
  host: string
  port: string
  security: MailServer["security"]
  username: string
  password: string
  from: string
  allowPrivate: boolean
}

export type MailServerProblems = Partial<Record<keyof MailServerInput, string>>

export const securityLabels: Record<MailServer["security"], string> = {
  starttls: "STARTTLS",
  tls: "TLS",
  none: "Not encrypted",
}

export function inputOf(server: MailServer | null): MailServerInput {
  return {
    host: server?.host ?? "",
    port: String(server?.port ?? 587),
    security: server?.security ?? "starttls",
    username: server?.username ?? "",
    password: "",
    from: server?.from_address ?? "",
    allowPrivate: server?.allow_private ?? false,
  }
}

export function keepsPassword(
  server: MailServer | null,
  input: MailServerInput
): boolean {
  return (
    server !== null &&
    server.password_set &&
    server.host === input.host.trim().toLowerCase() &&
    server.port === Number(input.port) &&
    server.security === input.security &&
    server.username === input.username.trim() &&
    server.allow_private === input.allowPrivate
  )
}

export function mailServerProblems(
  server: MailServer | null,
  input: MailServerInput
): MailServerProblems {
  const problems: MailServerProblems = {}
  const host = input.host.trim()
  if (host === "") problems.host = "Enter the mail server's domain name."
  else if (/[/:@\s]/.test(host) || !host.includes(".")) {
    problems.host = "Enter only a full domain name, like smtp.example.com."
  }
  const port = Number(input.port)
  if (!/^\d+$/.test(input.port.trim()) || port < 1 || port > 65535) {
    problems.port = "Enter a port from 1 to 65535."
  }
  if (!input.from.includes("@")) {
    problems.from = "Enter an email address, like alerts@example.com."
  }
  if (input.security === "none") return problems
  if (input.username.trim() === "" && input.password !== "") {
    problems.username = "Enter the username of this password."
  }
  if (
    input.username.trim() !== "" &&
    input.password === "" &&
    !keepsPassword(server, input)
  ) {
    problems.password =
      server?.password_set === true
        ? "Enter the password again, because the sign-in or the server changed."
        : "Enter the password."
  }
  return problems
}

export function mailServerBody(input: MailServerInput): MailServerBody {
  const username = input.username.trim()
  const signsIn = input.security !== "none" && username !== ""
  return {
    host: input.host.trim(),
    port: Number(input.port),
    security: input.security,
    from_address: input.from.trim(),
    allow_private: input.allowPrivate,
    ...(signsIn ? { username } : {}),
    ...(signsIn && input.password !== "" ? { password: input.password } : {}),
  }
}

export function mailServerProblemText(error: unknown): string {
  if (!(error instanceof ApiError)) return loadProblemText(error)
  switch (error.code) {
    case "secret_key_missing":
      return "Set OBSERVEBASE_SECRET_KEY on the server and restart."
    case "private_address_refused":
      return "Only a Superuser can save a private address on this server."
    case "mail_server_changed":
      return "Someone else changed the mail server at the same time. Try again."
    case "mail_server_missing":
      return "Set a mail server first."
    case "nobody_to_notify":
      return "There is no active user to notify."
  }
  return error.message
}

const errorTexts: Record<string, string> = {
  mail_server_missing: "No mail server is set",
  secret_unreadable:
    "The mail server's password cannot be read; enter it again",
  user_removed: "The user is no longer active in this workspace",
  invalid_address: "The user has no valid email address",
  expired: "It waited more than 24 hours",
  internal: "The server had a problem",
  unreachable: "The mail server could not be reached",
  blocked_address: "The mail server has a private address",
  domain_not_allowed: "The mail server is not on the outbound allowlist",
  tls_failed: "The mail server did not start an encrypted connection",
  login_refused: "The mail server refused the username or password",
  sender_refused: "The mail server refused the sender",
  recipient_refused: "The mail server refused the recipient",
  message_refused: "The mail server refused the message",
}

export function notificationErrorText(
  code: string,
  status: number | null
): string {
  const text = errorTexts[code] ?? code
  return status === null ? text : `${text} (${status})`
}
