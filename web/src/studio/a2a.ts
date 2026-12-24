import type { ProblemTexts } from "@/api/errors"
import type { components } from "@/api/schema.gen"

import type {
  CreateCustomAgent,
  CustomAgent,
  UpdateCustomAgent,
} from "./queries"

export type A2AConnection = NonNullable<CustomAgent["a2a"]>
export type A2AAuthKind = NonNullable<CreateCustomAgent["auth_kind"]>
export type A2ARole = NonNullable<CreateCustomAgent["role"]>
export type A2AWriteMode = NonNullable<CreateCustomAgent["write_mode"]>

export type A2ACardPreview = components["schemas"]["A2ACardPreview"]

export type A2AForm = {
  cardUrl: string
  authKind: A2AAuthKind
  secret: string
  clientId: string
  role: A2ARole
  writeMode: A2AWriteMode
  allowPrivate: boolean
}

export type A2AFormProblems = Partial<
  Record<"cardUrl" | "secret" | "clientId", string>
>

export const blankA2AForm: A2AForm = {
  cardUrl: "",
  authKind: "",
  secret: "",
  clientId: "",
  role: "viewer",
  writeMode: "propose",
  allowPrivate: false,
}

export const authKinds: readonly { value: A2AAuthKind; label: string }[] = [
  { value: "", label: "None" },
  { value: "bearer", label: "Bearer token" },
  { value: "api_key", label: "API key" },
  { value: "oauth2_client_credentials", label: "OAuth client credentials" },
]

export const a2aRoles: readonly { value: A2ARole; label: string }[] = [
  { value: "viewer", label: "Viewer" },
  { value: "editor", label: "Editor" },
  { value: "admin", label: "Admin" },
]

export const writeModes: readonly { value: A2AWriteMode; label: string }[] = [
  { value: "propose", label: "Proposed for a user to apply" },
  { value: "direct", label: "Written directly" },
]

const secretNames: Record<Exclude<A2AAuthKind, "">, string> = {
  bearer: "token",
  api_key: "API key",
  oauth2_client_credentials: "client secret",
}

export function secretLabel(kind: A2AAuthKind): string {
  if (kind === "") return "Secret"
  const name = secretNames[kind]
  return name.charAt(0).toUpperCase() + name.slice(1)
}

export function authKindText(kind: A2AConnection["auth_kind"]): string {
  return authKinds.find((k) => k.value === (kind ?? ""))?.label ?? "None"
}

export function roleText(role: A2ARole): string {
  return a2aRoles.find((r) => r.value === role)?.label ?? role
}

export function writeModeText(mode: A2AWriteMode): string {
  return writeModes.find((m) => m.value === mode)?.label ?? mode
}

export function a2aEditForm(stored: A2AConnection): A2AForm {
  return {
    cardUrl: stored.card_url,
    authKind: stored.auth_kind ?? "",
    secret: "",
    clientId: "",
    role: stored.role,
    writeMode: stored.write_mode,
    allowPrivate: stored.allow_private,
  }
}

function keepsStoredSecret(form: A2AForm, stored?: A2AConnection): boolean {
  return (
    stored !== undefined &&
    stored.secret_set &&
    form.authKind === (stored.auth_kind ?? "") &&
    form.clientId.trim() === ""
  )
}

export function a2aFormProblems(
  form: A2AForm,
  stored?: A2AConnection
): A2AFormProblems {
  const out: A2AFormProblems = {}
  if (form.cardUrl.trim() === "") {
    out.cardUrl = "Enter the agent card URL or the agent's base URL."
  }
  if (form.authKind === "") return out
  if (form.secret === "" && !keepsStoredSecret(form, stored)) {
    out.secret = `Enter the ${secretNames[form.authKind]}.`
  }
  const needsClientId =
    form.authKind === "oauth2_client_credentials" &&
    form.clientId.trim() === "" &&
    !(stored?.auth_kind === form.authKind && stored.secret_set)
  if (needsClientId) out.clientId = "Enter the client ID."
  return out
}

function credential(form: A2AForm) {
  if (form.authKind === "") return {}
  return {
    auth_kind: form.authKind,
    secret: form.secret,
    ...(form.authKind === "oauth2_client_credentials"
      ? { client_id: form.clientId.trim() }
      : {}),
  }
}

export function a2aCreateBody(form: A2AForm): CreateCustomAgent {
  return {
    protocol: "a2a",
    card_url: form.cardUrl.trim(),
    ...credential(form),
    role: form.role,
    write_mode: form.writeMode,
    allow_private: form.allowPrivate,
  }
}

function credentialPatch(
  form: A2AForm,
  stored: A2AConnection
): UpdateCustomAgent {
  const kind = stored.auth_kind ?? ""
  if (form.authKind !== kind) {
    return form.authKind === "" ? { auth_kind: "" } : credential(form)
  }
  const clientId = form.clientId.trim()
  return {
    ...(form.secret === "" ? {} : { secret: form.secret }),
    ...(clientId === "" ? {} : { client_id: clientId }),
  }
}

export function a2aPatchBody(
  form: A2AForm,
  stored: A2AConnection
): UpdateCustomAgent {
  const cardUrl = form.cardUrl.trim()
  return {
    ...(cardUrl === stored.card_url ? {} : { card_url: cardUrl }),
    ...credentialPatch(form, stored),
    ...(form.role === stored.role ? {} : { role: form.role }),
    ...(form.writeMode === stored.write_mode
      ? {}
      : { write_mode: form.writeMode }),
    ...(form.allowPrivate === stored.allow_private
      ? {}
      : { allow_private: form.allowPrivate }),
  }
}

export function endpointHost(url: string): string {
  try {
    return new URL(url).host
  } catch {
    return url
  }
}

export function a2aSummary(a2a: A2AConnection): string {
  const changes = a2a.write_mode === "direct" ? "writes directly" : "proposes"
  return `${endpointHost(a2a.endpoint_url)} · ${changes}`
}

export const bindingText: Record<A2ACardPreview["binding"], string> = {
  JSONRPC: "JSON-RPC",
  "HTTP+JSON": "HTTP+JSON",
}

export function cardMeta(card: A2ACardPreview): string {
  return [
    "A2A 1.0",
    bindingText[card.binding],
    ...(card.streaming ? ["streaming"] : []),
  ].join(" · ")
}

export function readCardBody(form: Pick<A2AForm, "cardUrl" | "allowPrivate">) {
  return { card_url: form.cardUrl.trim(), allow_private: form.allowPrivate }
}

export const a2aProblems: ProblemTexts = {
  codes: {
    a2a_card_unreachable: "The card could not be read.",
    a2a_card_invalid: "Not an A2A agent card.",
    a2a_no_supported_binding: "The card has no supported interface.",
    a2a_auth_not_offered: "The card does not offer this sign-in.",
    a2a_agent_limit:
      "This workspace already has 20 A2A agents. Remove one to add another.",
    a2a_secret_needed:
      "The card sends the agent's credential to a new host. Enter the secret again, or set the sign-in to None.",
    custom_agent_name_taken: "Another agent already has this name.",
  },
  notFound: "This agent no longer exists.",
}
