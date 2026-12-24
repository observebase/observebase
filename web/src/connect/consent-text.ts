export function clientText(name: string | null): string {
  return name ?? "an unnamed MCP client"
}

export function clientTextAtStart(name: string | null): string {
  return name ?? "An unnamed MCP client"
}

export function remoteWarning(name: string | null, host: string): string {
  const given =
    name === null ? "It gave no name" : `"${name}" is only the name it gave`
  return `Unverified client. ${given}, and approving sends your access to ${host}, not to this computer. Approve only if you started this connection yourself, from a service you trust at that address.`
}

export function returnUrl(raw: string): string | null {
  let url: URL
  try {
    url = new URL(raw)
  } catch {
    return null
  }
  return url.protocol === "https:" || url.protocol === "http:" ? raw : null
}
