import { useQuery } from "@tanstack/react-query"
import { useSearch } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"

import { folderLabel } from "./folder-label"
import { savedSearchesQuery, type SavedSearch } from "./queries"
import { useOpenSavedSearch } from "./saved-open"

export function SavedSearchesMenu({ kind }: { kind: SavedSearch["kind"] }) {
  const open = useOpenSavedSearch()
  const query = useQuery(savedSearchesQuery({ kind }))
  const items = query.data?.saved_searches ?? []
  const savedId = useSearch({ strict: false, select: (search) => search.saved })
  const current = items.find((saved) => saved.id === savedId) ?? null

  let empty = "No saved searches match."
  if (query.isPending) empty = "Loading..."
  else if (query.isError) empty = loadProblemText(query.error)
  else if (items.length === 0) empty = "No saved searches yet."

  return (
    <Combobox<SavedSearch>
      items={items}
      value={current}
      itemToStringLabel={(saved) => saved.title}
      itemToStringValue={(saved) => saved.id}
      filter={(saved, text) =>
        `${saved.title} ${saved.folder.title}`
          .toLowerCase()
          .includes(text.trim().toLowerCase())
      }
      onValueChange={(saved) => {
        if (saved !== null) open(saved)
      }}
    >
      <ComboboxInput
        aria-label="Saved searches"
        placeholder="Saved searches"
        triggerLabel="Show saved searches"
        className="w-44 @max-[900px]/top:w-32"
      />
      <ComboboxContent className="w-80">
        <ComboboxEmpty>{empty}</ComboboxEmpty>
        <ComboboxList>
          {(saved: SavedSearch) => (
            <ComboboxItem key={saved.id} value={saved}>
              <span className="min-w-0 flex-1 truncate">{saved.title}</span>
              <span className="shrink-0 text-xs text-muted-foreground">
                {folderLabel(saved.folder)}
              </span>
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}
