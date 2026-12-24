const slashed = /^\/(.*?)\/([dgimsuvy]*)$/

export function compileAnchoredPattern(pattern: string): RegExp | null {
  try {
    return new RegExp(`^(?:${pattern})$`)
  } catch {
    return null
  }
}

export function compileNamePattern(pattern: string): RegExp | null {
  if (!pattern.startsWith("/")) return compileAnchoredPattern(pattern)
  const match = slashed.exec(pattern)
  if (!match) return null
  const [, source = "", flags = ""] = match
  const kept = new Set(flags.replace(/[gy]/g, ""))
  try {
    return new RegExp(source, [...kept].join(""))
  } catch {
    return null
  }
}
