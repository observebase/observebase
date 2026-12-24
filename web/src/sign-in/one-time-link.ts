export type OneTimeLink = { kind: "setup" | "sign_in"; token: string }

export function oneTimeLink(hash: string): OneTimeLink | null {
  const [kind, token = ""] = hash.split("=", 2)
  if (token === "") return null
  return kind === "setup" || kind === "sign_in" ? { kind, token } : null
}
