import { Fragment } from "react"
import { useRouterState } from "@tanstack/react-router"

import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { keyLabel } from "./chords"
import {
  shortcutGroups,
  shortcutPlace,
  type ShortcutPlace,
  type ShortcutRow,
} from "./shortcut-groups"
import { useShortcutsStore } from "./shortcuts-store"
import { useDashboardShortcuts } from "./use-dashboard-shortcuts"

function Keys({ keys }: { keys: readonly string[] }) {
  return (
    <span className="flex items-center gap-1">
      {keys.map((key, index) => (
        <Fragment key={keys.slice(0, index + 1).join(" ")}>
          {index > 0 ? (
            <span className="text-xs text-muted-foreground">then</span>
          ) : null}
          <kbd className="min-w-6 rounded-sm border px-1.5 py-0.5 text-center text-xs">
            {keyLabel(key)}
          </kbd>
        </Fragment>
      ))}
    </span>
  )
}

function Rows({ rows }: { rows: readonly ShortcutRow[] }) {
  return (
    <dl className="grid grid-cols-[max-content_1fr] items-center gap-x-4 gap-y-2 text-13">
      {rows.map((row) => (
        <Fragment key={row.description}>
          <dt>
            <Keys keys={row.keys} />
          </dt>
          <dd>{row.description}</dd>
        </Fragment>
      ))}
    </dl>
  )
}

function ShortcutsDialog({
  open,
  onOpenChange,
  place,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  place: ShortcutPlace
}) {
  const groups = shortcutGroups(navigator.userAgent, place)
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>Keyboard shortcuts</DialogTitle>
        </DialogHeader>
        {groups.map((group) =>
          group.title === null ? (
            <Rows key="app" rows={group.rows} />
          ) : (
            <section
              key={group.title}
              aria-label={group.title}
              className="flex flex-col gap-2"
            >
              <h3 className="text-xs font-medium text-muted-foreground">
                {group.title}
              </h3>
              <Rows rows={group.rows} />
            </section>
          )
        )}
      </DialogContent>
    </Dialog>
  )
}

export function ShortcutsHost() {
  const open = useShortcutsStore((state) => state.open)
  const setOpen = useShortcutsStore((state) => state.setOpen)
  const place = useRouterState({
    select: (state) =>
      shortcutPlace(state.matches.map((match) => match.routeId)),
  })
  useDashboardShortcuts({ help: () => setOpen(true) })
  return <ShortcutsDialog open={open} onOpenChange={setOpen} place={place} />
}
