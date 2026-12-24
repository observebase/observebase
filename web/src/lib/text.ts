export function lowerFirst(text: string): string {
  return text.charAt(0).toLowerCase() + text.slice(1)
}

export function upperFirst(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export function nameParts(name: string): string[] {
  return name.split(/(?<=[._])|(?<=[a-z0-9])(?=[A-Z])/)
}

export function countText(
  value: number,
  options: { cap?: number | undefined; more?: boolean } = {}
): string {
  const { cap, more = false } = options
  if (cap !== undefined && value > cap) return `${cap}+`
  const text = value.toLocaleString("en")
  return more ? `${text}+` : text
}
