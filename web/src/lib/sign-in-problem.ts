import { docsPageUrl } from "./docs"

const errorMessages: Record<string, string> = {
  access_denied: "Sign-in was cancelled.",
  email_not_allowed: "This account is not allowed to sign in.",
  account_deactivated:
    "This account was deactivated by an Admin. Ask an Admin to reactivate it.",
  groups_left_out:
    "Your identity provider left your groups out of this sign-in, so your role is unknown. Ask an Admin to limit the groups it sends.",
  unavailable: "The identity provider is unavailable. Try again shortly.",
  too_many_sign_ins:
    "Too many sign-in attempts from your network. Wait a minute and try again.",
  session_unavailable: "Observebase is unavailable. Try again shortly.",
  sign_in_off:
    "This server has no identity provider, so you sign in with a one-time link. On first start the server's log shows a setup link. After that, run observebase-server sign-in-link where the server runs.",
  link_refused:
    "This link was already used, has expired or no longer applies. Run observebase-server sign-in-link where the server runs to get a new one.",
  invalid_email: "Enter a full email address, such as you@example.com.",
}

type SignInAction =
  | { kind: "sign-in"; label: string }
  | { kind: "docs"; label: string; href: string }

const signIn: SignInAction = { kind: "sign-in", label: "Sign in" }

export function signInMessage(code: string): string {
  return Object.hasOwn(errorMessages, code)
    ? (errorMessages[code] ?? "")
    : "Sign-in failed. Try again."
}

export function signInAction(code: string | undefined): SignInAction {
  if (code === "sign_in_off") {
    return {
      kind: "docs",
      label: "Read how to sign in",
      href: docsPageUrl(
        "get-started/install#sign-in-without-an-identity-provider"
      ),
    }
  }
  if (code === "account_deactivated" || code === "email_not_allowed") {
    return { kind: "sign-in", label: "Sign in with another account" }
  }
  return signIn
}
