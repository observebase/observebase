import { useState } from "react"
import { useQuery } from "@tanstack/react-query"

import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import { couldNotLoad } from "@/lib/copy"
import { useDebouncedValue } from "@/lib/use-debounced-value"

import { serviceOwnersQuery, type OwnerChoice } from "./queries"
import type { ServiceOwner } from "./search"

const searchDelayMs = 200

type Props = {
  id: string
  value: ServiceOwner | null
  onChange: (next: ServiceOwner | null) => void
  disabled: boolean
}

export function OwnerPicker({ id, value, onChange, disabled }: Props) {
  const [text, setText] = useState("")
  const typed = text.trim()
  const search = useDebouncedValue(typed, typed, searchDelayMs)
  const owners = useQuery(serviceOwnersQuery(search))
  return (
    <Combobox<OwnerChoice>
      items={owners.data?.owners ?? []}
      filter={null}
      value={value}
      disabled={disabled}
      itemToStringLabel={(owner) => owner.name}
      isItemEqualToValue={(a, b) => a.kind === b.kind && a.id === b.id}
      onInputValueChange={(next, details) =>
        setText(details.reason === "input-change" ? next : "")
      }
      onValueChange={(next) =>
        onChange(
          next === null
            ? null
            : { kind: next.kind, id: next.id, name: next.name }
        )
      }
    >
      <ComboboxInput
        id={id}
        disabled={disabled}
        placeholder="No owner"
        showClear={value !== null}
        clearLabel="Remove the owner"
        className="w-full"
      />
      <ComboboxContent>
        <ComboboxEmpty>
          {owners.isError
            ? couldNotLoad("owners")
            : owners.isPending
              ? "Loading owners"
              : "No one found"}
        </ComboboxEmpty>
        <ComboboxList>
          {(owner: OwnerChoice) => (
            <ComboboxItem key={`${owner.kind}:${owner.id}`} value={owner}>
              <span className="truncate">{owner.name}</span>
              <span className="ml-auto truncate text-xs text-muted-foreground">
                {owner.kind === "user_group" ? "User group" : owner.email}
              </span>
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}
