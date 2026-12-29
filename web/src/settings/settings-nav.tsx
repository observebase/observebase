import { Link, useNavigate } from "@tanstack/react-router"

import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { cn } from "@/lib/utils"

import type { SettingsGroup } from "./sections"

const closePanels = (prev: { connection?: string; sync?: string }) => ({
  ...prev,
  panel: undefined,
  webhook: undefined,
})

function groupKey(group: SettingsGroup): string {
  return group.label ?? group.sections.map((section) => section.id).join(" ")
}

export function SettingsNav({
  groups,
  selected,
}: {
  groups: readonly SettingsGroup[]
  selected: string
}) {
  return (
    <nav
      aria-label="Settings sections"
      className="sticky top-0 flex w-[200px] flex-none flex-col gap-0.5 narrow:hidden"
    >
      {groups.map((group, index) => (
        <div
          key={groupKey(group)}
          role={group.label === null ? undefined : "group"}
          aria-labelledby={
            group.label === null ? undefined : `settings-group-${String(index)}`
          }
          className={cn(
            "flex flex-col gap-0.5",
            index > 0 && group.label === null && "mt-3 border-t pt-3"
          )}
        >
          {group.label === null ? null : (
            <div
              id={`settings-group-${String(index)}`}
              className="px-2.5 pt-4 pb-1.5 text-xs font-medium text-muted-foreground"
            >
              {group.label}
            </div>
          )}
          {group.sections.map((section) => (
            <Link
              key={section.id}
              to="/settings"
              search={closePanels}
              hash={section.id}
              activeOptions={{ includeHash: true }}
              aria-current={section.id === selected ? "page" : undefined}
              className={cn(
                "flex h-7 items-center rounded-control px-2.5 text-13 text-foreground outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:bg-muted aria-[current=page]:font-medium aria-[current=page]:text-foreground",
                group.label !== null && "ml-2.5"
              )}
            >
              {section.label}
            </Link>
          ))}
        </div>
      ))}
    </nav>
  )
}

export function SettingsSectionSelect({
  groups,
  selected,
}: {
  groups: readonly SettingsGroup[]
  selected: string
}) {
  const navigate = useNavigate()
  const items = groups.flatMap((group) =>
    group.sections.map((section) => ({
      value: section.id,
      label: section.label,
    }))
  )
  return (
    <Select
      items={items}
      value={selected}
      onValueChange={(next: string | null) => {
        if (next === null) return
        void navigate({ to: "/settings", hash: next, search: closePanels })
      }}
    >
      <SelectTrigger
        aria-label="Settings section"
        className="hidden h-11 w-full narrow:flex"
      >
        <SelectValue className="flex-1 text-left font-medium" />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {groups.map((group) => (
          <SelectGroup key={groupKey(group)}>
            {group.label === null ? null : (
              <SelectLabel>{group.label}</SelectLabel>
            )}
            {group.sections.map((section) => (
              <SelectItem
                key={section.id}
                value={section.id}
                className="min-h-11"
              >
                {section.label}
              </SelectItem>
            ))}
          </SelectGroup>
        ))}
      </SelectContent>
    </Select>
  )
}
