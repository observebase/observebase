import type { components } from "@/api/schema.gen"
import { Badge } from "@/components/ui/badge"
import { contextLabel } from "@/conversation/context-refs"

export function RunContext({
  refs,
}: {
  refs: readonly components["schemas"]["ContextRef"][]
}) {
  if (refs.length === 0) return null
  return (
    <ul
      aria-label="Context the question carries"
      className="m-0 flex list-none flex-wrap gap-1.5 p-0"
    >
      {refs.map((ref) => {
        const { label, title } = contextLabel(ref)
        return (
          <li
            key={`${ref.kind}:${ref.id ?? ""}:${ref.parent_id ?? ""}:${label}`}
            title={title}
            className="flex max-w-full"
          >
            <Badge className="min-w-0">
              <span className="truncate">{label}</span>
            </Badge>
          </li>
        )
      })}
    </ul>
  )
}
