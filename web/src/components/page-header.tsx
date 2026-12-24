import { useContext, type ReactNode } from "react"
import { createPortal } from "react-dom"

import { cn } from "@/lib/utils"
import { useCrumbs } from "@/shell/crumbs"
import { headingInPhoneBar } from "@/shell/phone-title"
import { ActionsHostContext } from "@/shell/top-row-actions"
import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"

type Props = {
  title: string
  actions?: ReactNode
  headingId?: string
}

export function PageHeader({ title, actions, headingId }: Props) {
  const { crumbs } = useCrumbs()
  const actionsHost = useContext(ActionsHostContext)
  const inBar = headingInPhoneBar(title, crumbs)
  const actionRow = actions ? (
    <div className="flex flex-wrap items-center gap-2">{actions}</div>
  ) : null
  const inlineActions = actionsHost ? null : actionRow
  return (
    <>
      <TopRowTitle>
        <span aria-current="page" className={topRowTitleClass}>
          {title}
        </span>
      </TopRowTitle>
      {actionsHost && actionRow ? createPortal(actionRow, actionsHost) : null}
      <div
        className={cn(
          "mb-4 flex flex-wrap items-center justify-end gap-x-6 gap-y-3",
          !inlineActions && "sr-only",
          !inlineActions && !inBar && "narrow:not-sr-only"
        )}
      >
        <h1
          id={headingId}
          className={cn(
            "sr-only",
            !inBar &&
              "narrow:not-sr-only narrow:mr-auto narrow:text-xl/8 narrow:font-semibold"
          )}
        >
          {title}
        </h1>
        {inlineActions}
      </div>
    </>
  )
}
