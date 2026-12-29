import { TagIcon } from "lucide-react"

import { withoutKeys } from "@/lib/without-keys"
import {
  DropdownMenuCheckboxItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from "@/components/ui/dropdown-menu"
import { useDashboardSearch, useSetDashboardSearch } from "@/dashboards/search"

import { useKnownAnnotationTags } from "./queries"

export type TagFilter = {
  label: string
  choices: string[]
  selected: string[]
  apply: (tags: string[]) => void
}

export function useTagFilter(dashboardId: string): TagFilter | null {
  const known = useKnownAnnotationTags(dashboardId)
  const selected = useDashboardSearch().ann ?? []
  const setSearch = useSetDashboardSearch()
  const knownTags = new Set(known)
  if (known.length === 0 && selected.length === 0) return null
  return {
    label: `Annotations: ${selected.length === 0 ? "All" : selected.join(", ")}`,
    choices: [...known, ...selected.filter((tag) => !knownTags.has(tag))],
    selected,
    apply: (tags) =>
      setSearch(
        (state) =>
          tags.length === 0
            ? withoutKeys(state, ["ann"])
            : { ...state, ann: tags },
        { replace: true }
      ),
  }
}

function TagChoices({ filter }: { filter: TagFilter }) {
  const { choices, selected, apply } = filter
  const checked = new Set(selected)
  return (
    <>
      <DropdownMenuCheckboxItem
        checked={selected.length === 0}
        onCheckedChange={() => apply([])}
      >
        All annotations
      </DropdownMenuCheckboxItem>
      <DropdownMenuSeparator />
      {choices.map((tag) => (
        <DropdownMenuCheckboxItem
          key={tag}
          checked={checked.has(tag)}
          onCheckedChange={(include) =>
            apply(
              include
                ? [...selected, tag]
                : selected.filter((item) => item !== tag)
            )
          }
        >
          {tag}
        </DropdownMenuCheckboxItem>
      ))}
    </>
  )
}

export function AnnotationFilterItem({ filter }: { filter: TagFilter }) {
  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger title={filter.label} className="max-w-[40ch]">
        <TagIcon aria-hidden="true" />
        <span className="truncate">{filter.label}</span>
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="max-w-[calc(100vw-32px)] wrap-anywhere">
        <TagChoices filter={filter} />
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  )
}
