import { Breadcrumb } from "./breadcrumb"
import { useCrumbs } from "./crumbs"
import { TopRowInboxBell } from "./inbox-bell"

export function TopRow({
  setActionsHost,
  setTitleHost,
  setLeadHost,
  crumbHidden,
  inbox,
}: {
  setActionsHost: (element: HTMLDivElement | null) => void
  setLeadHost: (element: HTMLSpanElement | null) => void
  setTitleHost: (element: HTMLSpanElement | null) => void
  crumbHidden: boolean
  inbox: boolean
}) {
  const { crumbs } = useCrumbs()
  const hidden = crumbHidden || crumbs.length === 0
  return (
    <header className="@container/top flex min-h-header flex-wrap items-center justify-between gap-x-4 gap-y-1.5 px-6 py-[9px] narrow:justify-end narrow:px-4 narrow:has-[[data-slot=top-row-actions]:empty]:hidden beside-toggle:pl-[52px]">
      {hidden ? null : (
        <div className="flex min-w-28 flex-1 items-center gap-2 narrow:hidden">
          <span
            ref={setLeadHost}
            data-slot="top-row-lead"
            className="flex flex-none items-center empty:hidden"
          />
          <Breadcrumb setTitleHost={setTitleHost} />
        </div>
      )}
      <div className="ml-auto flex max-w-full items-center justify-end gap-1.5">
        <div
          ref={setActionsHost}
          data-slot="top-row-actions"
          className="flex min-w-0 flex-wrap items-center justify-end gap-1.5"
        />
        {inbox ? <TopRowInboxBell /> : null}
      </div>
    </header>
  )
}
