export function loopbackUrl(raw: string): string | null {
  let url: URL
  try {
    url = new URL(raw)
  } catch {
    return null
  }
  const loopback = url.hostname === "127.0.0.1" || url.hostname === "[::1]"
  return url.protocol === "http:" && loopback ? raw : null
}

export function computerText(label: string | null): string {
  return label ?? "a computer that gave no name"
}
