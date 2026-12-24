import { Link } from "@tanstack/react-router"
import { useEffect, useRef } from "react"

import { cn } from "@/lib/utils"

import { titleCutCrumb } from "./crumb-title"
import { useCrumbs } from "./crumbs"
import { topRowCrumbClass, topRowTitleClass } from "./top-row-title"

export function Breadcrumb({
  setTitleHost,
}: {
  setTitleHost: (element: HTMLSpanElement | null) => void
}) {
  const { crumbs, pageTitle } = useCrumbs()
  const last = crumbs.length - 1
  const nav = useRef<HTMLElement>(null)
  useEffect(() => {
    const element = nav.current
    if (element === null) return
    const titleCut = (event: Event) => {
      if (event.target !== null) titleCutCrumb(event.target, element)
    }
    element.addEventListener("pointerover", titleCut)
    element.addEventListener("focusin", titleCut)
    return () => {
      element.removeEventListener("pointerover", titleCut)
      element.removeEventListener("focusin", titleCut)
    }
  }, [])
  return (
    <nav
      ref={nav}
      aria-label="Breadcrumb"
      className="flex min-w-0 items-center gap-2 text-13 has-[[data-slot=top-row-title]:not(:empty)]:[&>[data-slot=crumb-current]]:hidden"
    >
      {crumbs.map((crumb, index) =>
        index === last && !pageTitle ? (
          <span
            key={crumb.label}
            title={crumb.label}
            aria-current="page"
            data-slot="crumb-current"
            className={topRowTitleClass}
          >
            {crumb.label}
          </span>
        ) : (
          <span key={crumb.label} className="contents">
            {crumb.to ? (
              <Link
                to={crumb.to}
                className={cn(
                  topRowCrumbClass,
                  "rounded-control text-muted-foreground no-underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
                )}
              >
                {crumb.label}
              </Link>
            ) : (
              <span className={cn(topRowCrumbClass, "text-muted-foreground")}>
                {crumb.label}
              </span>
            )}
            <span aria-hidden="true" className="shrink-0 text-muted-foreground">
              /
            </span>
          </span>
        )
      )}
      <span
        ref={setTitleHost}
        data-slot="top-row-title"
        className="flex min-w-0 items-center gap-1.5 empty:hidden"
      />
    </nav>
  )
}
