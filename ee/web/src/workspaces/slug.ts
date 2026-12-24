const maxSlugLength = 63
const slugPattern = /^[a-z0-9]+(-[a-z0-9]+)*$/
const maxNameLength = 80

export function suggestSlug(name: string): string {
  return name
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .slice(0, maxSlugLength)
    .replace(/^-+|-+$/g, "")
}

export function slugProblem(slug: string): string | null {
  if (slug === "") return "Enter an address."
  if (slug.length > maxSlugLength) return "Use at most 63 characters."
  return slugPattern.test(slug)
    ? null
    : "Use lowercase letters, digits and single hyphens, with no hyphen at either end."
}

export function nameProblem(name: string): string | null {
  const text = name.trim()
  if (text === "") return "Enter a name."
  if (Array.from(text).length > maxNameLength) {
    return "Use at most 80 characters."
  }
  return /[\r\n]/.test(text) ? "Use one line." : null
}
