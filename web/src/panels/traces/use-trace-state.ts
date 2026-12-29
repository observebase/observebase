import { useCallback, useMemo, useState } from "react"

import { foldPage, noGroups, revealSpan, type FoldGroup } from "./fold"
import { ancestorIds } from "./span-filters"
import type { TraceViewProps } from "./traces-panel"

const noOpened: ReadonlyMap<string, number> = new Map()

function withoutIds(
  set: ReadonlySet<string>,
  ids: readonly string[]
): ReadonlySet<string> {
  if (!ids.some((id) => set.has(id))) return set
  const next = new Set(set)
  for (const id of ids) next.delete(id)
  return next
}

export function useTraceState(props: TraceViewProps) {
  const { model } = props
  const [internalCollapsed, setInternalCollapsed] = useState<
    ReadonlySet<string>
  >(new Set())
  const [internalOpenId, setInternalOpenId] = useState<string | null>(null)
  const [opened, setOpened] = useState<ReadonlyMap<string, number>>(noOpened)
  const groups = props.fold ?? noGroups
  const wanted = props.collapsed ?? internalCollapsed
  const { onCollapsedChange } = props
  const setCollapsed = useCallback(
    (next: ReadonlySet<string>) => {
      onCollapsedChange?.(next)
      if (!onCollapsedChange) setInternalCollapsed(next)
    },
    [onCollapsedChange]
  )
  const openId = props.onOpenIdChange ? (props.openId ?? null) : internalOpenId
  const setOpenId = (id: string | null) => {
    props.onOpenIdChange?.(id)
    if (!props.onOpenIdChange) setInternalOpenId(id)
  }
  const openAncestors = useMemo(
    () => (openId === null ? [] : ancestorIds(model.spans, openId)),
    [model.spans, openId]
  )
  const collapsed = useMemo(
    () => withoutIds(wanted, openAncestors),
    [wanted, openAncestors]
  )
  const shown = useMemo(
    () =>
      openId === null
        ? opened
        : revealSpan(opened, groups, model.spans, openId),
    [opened, groups, model.spans, openId]
  )

  const uncover = useCallback(
    (id: string): boolean => {
      const ancestors = ancestorIds(model.spans, id)
      const collapsedAbove = ancestors.some((ancestor) => wanted.has(ancestor))
      const folds = revealSpan(opened, groups, model.spans, id)
      if (collapsedAbove) setCollapsed(withoutIds(wanted, ancestors))
      if (folds !== opened) setOpened(folds)
      return collapsedAbove || folds !== opened
    },
    [model.spans, wanted, opened, groups, setCollapsed]
  )

  const toggle = (id: string) => {
    const next = new Set(collapsed)
    if (!next.delete(id)) {
      next.add(id)
      if (openAncestors.includes(id)) setOpenId(null)
    }
    setCollapsed(next)
  }
  const openPath = new Set(openAncestors)
  const showFold = (group: FoldGroup, count: number) => {
    const next = new Map(shown)
    if (count > 0) {
      next.set(group.id, count)
    } else {
      next.delete(group.id)
      const holdsOpen = group.spans.some(
        (span) => span.id === openId || openPath.has(span.id)
      )
      if (holdsOpen) setOpenId(null)
    }
    setOpened(next)
  }
  const foldOpen = (group: FoldGroup) => (shown.get(group.id) ?? 0) > 0
  const toggleFold = (group: FoldGroup) =>
    showFold(group, foldOpen(group) ? 0 : foldPage)
  return {
    openId,
    setOpenId,
    collapsed,
    groups,
    shown,
    uncover,
    toggle,
    showFold,
    foldOpen,
    toggleFold,
  }
}

export type TraceState = ReturnType<typeof useTraceState>
