import { useEffect, useState, type ReactNode } from "react"
import * as z from "zod/mini"

import { Skeleton } from "@/components/ui/skeleton"
import { parseJson } from "@/lib/parse"
import { cn } from "@/lib/utils"

const rowsKey = "observebase-sidebar-rows"

const storedCounts = z.record(z.string(), z.unknown())

const rowCount = z.int().check(z.positive())

function readRows(): Record<string, unknown> {
  try {
    return parseJson(storedCounts, localStorage.getItem(rowsKey), {})
  } catch {
    return {}
  }
}

export function storedRows(list: string): number {
  const count = z.safeParse(rowCount, readRows()[list])
  return count.success ? count.data : 0
}

export function storeRows(list: string, count: number) {
  try {
    localStorage.setItem(
      rowsKey,
      JSON.stringify({ ...readRows(), [list]: count })
    )
  } catch {
    return
  }
}

export function useReservedRows(
  list: string,
  pending: boolean,
  count: number
): number {
  const [reserved] = useState(() => storedRows(list))
  useEffect(() => {
    if (!pending) storeRows(list, count)
  }, [list, pending, count])
  return reserved
}

export const subNavLinkClass =
  "flex h-7 items-center gap-2 rounded-control border border-transparent px-1.5 text-13 text-foreground no-underline outline-none hover:bg-nav-active focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:bg-nav-active narrow:h-11"

export const subNavMoreClass =
  "flex h-7 items-center rounded-control px-1.5 text-xs text-muted-foreground no-underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring narrow:h-11"

const branchClass =
  "*:relative *:pl-2.5 *:before:absolute *:before:-top-0.5 *:before:left-0 *:before:h-[calc(50%+2px)] *:before:w-2.5 *:before:rounded-bl-[8px] *:before:border-b *:before:border-l *:before:border-nav-branch *:not-last:after:absolute *:not-last:after:top-0 *:not-last:after:-bottom-0.5 *:not-last:after:left-0 *:not-last:after:border-l *:not-last:after:border-nav-branch"

export function SubNavList({
  label,
  children,
}: {
  label: string
  children: ReactNode
}) {
  return (
    <ul
      aria-label={label}
      className={cn("ml-[18px] flex flex-col gap-0.5", branchClass)}
    >
      {children}
    </ul>
  )
}

export function SubNavSkeleton({
  label,
  rows,
}: {
  label: string
  rows: number
}) {
  if (rows === 0) return null
  return (
    <SubNavList label={label}>
      {Array.from({ length: rows }, (_, index) => (
        <li
          key={index}
          aria-hidden="true"
          className="flex h-7 items-center pr-1.5 narrow:h-11"
        >
          <Skeleton className="h-3 w-3/4" />
        </li>
      ))}
    </SubNavList>
  )
}
