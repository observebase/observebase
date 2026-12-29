import { cleanText, lineRule, textError } from "@/lib/user-text"
import type { Dashboard } from "@/spec"

export type Details = { title: string; description: string; tags: string[] }

const maxTitleLength = 200
const maxDescriptionLength = 2000
const maxTags = 20
const tagPattern = /^[a-z0-9][a-z0-9_.-]{0,39}$/

function length(text: string): number {
  return Array.from(text).length
}

export function detailsOf(spec: Dashboard): Details {
  return {
    title: spec.title,
    description: spec.description ?? "",
    tags: spec.tags ?? [],
  }
}

function parseTags(text: string): { tags: string[] } | { error: string } {
  const tags = [
    ...new Set(
      text
        .split(/[\s,]+/)
        .map((tag) => tag.trim().toLowerCase())
        .filter((tag) => tag !== "")
    ),
  ]
  if (tags.length > maxTags) return { error: `Use at most ${maxTags} tags.` }
  const bad = tags.filter((tag) => !tagPattern.test(tag))
  if (bad.length > 0) {
    return {
      error: `Tags use letters, digits, dots, dashes and underscores, start with a letter or digit, and have at most 40 characters: ${bad.join(", ")}`,
    }
  }
  return { tags }
}

export function titleError(title: string): string | null {
  return textError("title", title, lineRule(maxTitleLength))
}

function descriptionError(text: string): string | null {
  if (length(text) > maxDescriptionLength) {
    return `Use at most ${maxDescriptionLength} characters.`
  }
  return null
}

export type DetailProblems = Record<keyof Details, string | null>

export function readDetails(
  title: string,
  description: string,
  tagsText: string
): { details: Details | null; problems: DetailProblems } {
  const parsed = parseTags(tagsText)
  const problems = {
    title: titleError(title),
    description: descriptionError(description),
    tags: "error" in parsed ? parsed.error : null,
  }
  if (
    "error" in parsed ||
    problems.title !== null ||
    problems.description !== null
  ) {
    return { details: null, problems }
  }
  return {
    details: {
      title: cleanText(title),
      description: description.trim(),
      tags: parsed.tags,
    },
    problems,
  }
}

export function applyDetails(spec: Dashboard, details: Details): Dashboard {
  const next: Dashboard = { ...spec, title: cleanText(details.title) }
  const description = details.description.trim()
  if (description === "") delete next.description
  else next.description = description
  if (details.tags.length === 0) delete next.tags
  else next.tags = details.tags
  return next
}

export function sameDetails(a: Details, b: Details): boolean {
  return (
    a.title === b.title &&
    a.description === b.description &&
    a.tags.length === b.tags.length &&
    a.tags.every((tag, index) => tag === b.tags[index])
  )
}

export function changedDetails(
  before: Details,
  after: Details
): Partial<Details> {
  const sameTags = sameDetails({ ...after, tags: before.tags }, after)
  return {
    ...(after.title === before.title ? {} : { title: after.title }),
    ...(after.description === before.description
      ? {}
      : { description: after.description }),
    ...(sameTags ? {} : { tags: after.tags }),
  }
}

export function detailsSummary(before: Details, after: Details): string {
  const onlyTitle = sameDetails({ ...after, title: before.title }, before)
  return onlyTitle && before.title !== after.title
    ? `Rename to "${after.title}"`
    : "Edit dashboard details"
}

export const layoutPendingReason = "Finish the layout first: save or discard it"

export function detailsBlockReason(state: {
  pinned: boolean
  editingLayout: boolean
  editingPanel: boolean
}): string | null {
  if (state.pinned) return "open the latest version first"
  if (state.editingLayout) return "finish the layout first"
  if (state.editingPanel) return "close the panel editor first"
  return null
}
