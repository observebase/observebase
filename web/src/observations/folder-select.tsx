import { useQuery } from "@tanstack/react-query"

import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { foldersQuery } from "@/folders/queries"

type Props = {
  value: string | null
  onChange: (folderId: string | null) => void
  disabled: boolean
  id: string
  describedBy?: string
}

export function FolderSelect({
  value,
  onChange,
  disabled,
  id,
  describedBy,
}: Props) {
  const folders = useQuery(foldersQuery())
  const editable = (folders.data ?? []).filter(
    (folder) => folder.permissions.edit
  )
  const fallback =
    editable.find((f) => f.own) ?? editable.find((f) => f.general)
  const placeholder =
    fallback === undefined
      ? "Default folder"
      : fallback.own
        ? "My Dashboards (default, private)"
        : `${fallback.title} (default)`
  const items = (folders.data ?? [])
    .filter((folder) => folder.permissions.edit)
    .toSorted((a, b) => Number(b.own) - Number(a.own))
    .map((folder) => ({
      value: folder.id,
      label: folder.title,
    }))
  return (
    <Select
      items={items}
      value={value}
      disabled={disabled}
      onValueChange={onChange}
    >
      <SelectTrigger id={id} aria-describedby={describedBy} className="w-full">
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
