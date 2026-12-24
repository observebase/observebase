import { Link, useNavigate } from "@tanstack/react-router"
import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react"
import type { MouseEvent, ReactNode } from "react"

import { Button, buttonVariants } from "@/components/ui/button"
import {
  hoverableWhenDisabled,
  useDisabledReason,
} from "@/components/ui/disabled-reason"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import {
  numberedPages,
  pageCountOf,
  pageSizes,
  rangeText,
  spanText,
  type PageSize,
  type PageState,
} from "@/lib/paging"
import { cn } from "@/lib/utils"

type SearchValue = string | number | string[] | undefined

type PagerSearch = (
  page: number,
  pageSize: PageSize
) => Record<string, SearchValue>

export type PagerNavigation =
  | {
      kind: "links"
      search: PagerSearch
      onNavigate?: (page: number) => void
    }
  | {
      kind: "buttons"
      onPage: (page: number) => void
      onPageSize: (size: PageSize) => void
    }

type PagerProps = {
  state: PageState
  noun: string
  qualifier?: string
  rangeOnly?: boolean
  note?: string
  busy?: boolean
  navigation: PagerNavigation
}

type Control = {
  page: number
  label: string
  className?: string
  current?: boolean
  children: ReactNode
}

const sizeOptions = pageSizes.map((size) => ({
  value: size,
  label: `${size} per page`,
}))

const firstPageReason = "You are on the first page."
const lastPageReason = "You are on the last page."
const unreachableReason = "There are no more pages."

const stepClass = "narrow:h-11"
const numberClass =
  "h-7 min-w-7 px-1.5 tabular-nums aria-[current=page]:bg-muted narrow:hidden"

function opensHere(event: MouseEvent): boolean {
  return !(event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)
}

function DisabledStep({
  label,
  reason,
  className,
  role,
  children,
}: {
  label: string
  reason: string
  role: "link" | "button"
  className: string
  children: ReactNode
}) {
  const { props, hint } = useDisabledReason(reason)
  return (
    <>
      <span
        role={role}
        tabIndex={0}
        aria-disabled="true"
        aria-label={label}
        className={cn(
          buttonVariants({ variant: "ghost", size: "sm" }),
          hoverableWhenDisabled,
          className
        )}
        {...props}
      >
        {children}
      </span>
      <span className="sr-only">{hint}</span>
    </>
  )
}

function LinkControl({
  control,
  navigation,
  pageSize,
}: {
  control: Control
  navigation: Extract<PagerNavigation, { kind: "links" }>
  pageSize: PageSize
}) {
  return (
    <Link
      to="."
      search={navigation.search(control.page, pageSize)}
      activeOptions={{ exact: true, includeSearch: true }}
      aria-label={control.label}
      aria-current={control.current === true ? "page" : undefined}
      onClick={(event) => {
        if (control.current !== true && opensHere(event)) {
          navigation.onNavigate?.(control.page)
        }
      }}
      className={cn(
        buttonVariants({ variant: "ghost", size: "sm" }),
        control.className
      )}
    >
      {control.children}
    </Link>
  )
}

function ButtonControl({
  control,
  navigation,
}: {
  control: Control
  navigation: Extract<PagerNavigation, { kind: "buttons" }>
}) {
  return (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      aria-label={control.label}
      aria-current={control.current === true ? "page" : undefined}
      className={control.className}
      onClick={
        control.current === true
          ? undefined
          : () => navigation.onPage(control.page)
      }
    >
      {control.children}
    </Button>
  )
}

function PagerControl({
  control,
  navigation,
  pageSize,
}: {
  control: Control
  navigation: PagerNavigation
  pageSize: PageSize
}) {
  return navigation.kind === "links" ? (
    <LinkControl
      control={control}
      navigation={navigation}
      pageSize={pageSize}
    />
  ) : (
    <ButtonControl control={control} navigation={navigation} />
  )
}

function PastTheEnd({
  state,
  last,
  navigation,
}: {
  state: PageState
  last: number
  navigation: PagerNavigation
}) {
  return (
    <div className="flex flex-wrap items-center gap-x-1">
      <p>{`Page ${state.page.toLocaleString("en")} has no rows.`}</p>
      <PagerControl
        control={{
          page: last,
          label: `Go to page ${last}`,
          className: "px-1 underline-offset-2 hover:underline",
          children: `Go to page ${last.toLocaleString("en")}`,
        }}
        navigation={navigation}
        pageSize={state.pageSize}
      />
    </div>
  )
}

function Step({
  direction,
  state,
  navigation,
}: {
  direction: "previous" | "next"
  state: PageState
  navigation: PagerNavigation
}) {
  const previous = direction === "previous"
  const enabled = previous ? state.hasPrev : state.hasNext
  const label = previous ? "Previous page" : "Next page"
  const icon = previous ? (
    <ChevronLeftIcon aria-hidden="true" />
  ) : (
    <ChevronRightIcon aria-hidden="true" />
  )
  const text = (
    <span className="narrow:sr-only">{previous ? "Previous" : "Next"}</span>
  )
  const content = previous ? (
    <>
      {icon}
      {text}
    </>
  ) : (
    <>
      {text}
      {icon}
    </>
  )
  if (!enabled) {
    const reason = previous
      ? firstPageReason
      : state.byOffset && state.total !== undefined
        ? lastPageReason
        : unreachableReason
    return (
      <DisabledStep
        label={label}
        reason={reason}
        className={stepClass}
        role={navigation.kind === "links" ? "link" : "button"}
      >
        {content}
      </DisabledStep>
    )
  }
  return (
    <PagerControl
      control={{
        page: state.page + (previous ? -1 : 1),
        label,
        className: stepClass,
        children: content,
      }}
      navigation={navigation}
      pageSize={state.pageSize}
    />
  )
}

function SizeSelect({
  pageSize,
  onSize,
}: {
  pageSize: PageSize
  onSize: (size: PageSize) => void
}) {
  return (
    <Select
      items={sizeOptions}
      value={pageSize}
      onValueChange={(size) => {
        if (size !== null) onSize(size)
      }}
    >
      <SelectTrigger
        size="sm"
        aria-label="Rows per page"
        className="narrow:h-11"
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="end">
        {sizeOptions.map((option) => (
          <SelectItem key={option.value} value={option.value}>
            {option.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function LinkSizeSelect({
  state,
  navigation,
}: {
  state: PageState
  navigation: Extract<PagerNavigation, { kind: "links" }>
}) {
  const navigate = useNavigate()
  return (
    <SizeSelect
      pageSize={state.pageSize}
      onSize={(size) =>
        void navigate({ to: ".", search: navigation.search(1, size) })
      }
    />
  )
}

export function Pager({
  state,
  noun,
  qualifier,
  rangeOnly = false,
  note,
  busy,
  navigation,
}: PagerProps) {
  const numbers = numberedPages(state)
  const last = pageCountOf(state)
  const pastTheEnd = state.rows === 0 && last !== null && state.page > last
  return (
    <div className="flex min-h-11 flex-wrap items-center justify-between gap-x-4 gap-y-2 py-1 text-xs">
      <div className="flex min-w-0 flex-col gap-0.5">
        {pastTheEnd ? (
          <PastTheEnd state={state} last={last} navigation={navigation} />
        ) : (
          <p className="tabular-nums">
            {rangeOnly
              ? spanText(state, noun)
              : rangeText(state, noun, qualifier)}
          </p>
        )}
        {note === undefined ? null : (
          <p className="text-muted-foreground">{note}</p>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-3">
        {navigation.kind === "links" ? (
          <LinkSizeSelect state={state} navigation={navigation} />
        ) : (
          <SizeSelect
            pageSize={state.pageSize}
            onSize={navigation.onPageSize}
          />
        )}
        <nav aria-label="Pagination" aria-busy={busy}>
          <ul className="flex items-center gap-1">
            <li>
              <Step
                direction="previous"
                state={state}
                navigation={navigation}
              />
            </li>
            {numbers.map((item) => (
              <li key={item} className="flex">
                {typeof item === "number" ? (
                  <PagerControl
                    control={{
                      page: item,
                      label: `Page ${item}`,
                      className: numberClass,
                      current: item === state.page,
                      children: item,
                    }}
                    navigation={navigation}
                    pageSize={state.pageSize}
                  />
                ) : (
                  <span
                    aria-hidden="true"
                    className="flex size-7 items-center justify-center text-muted-foreground narrow:hidden"
                  >
                    ...
                  </span>
                )}
              </li>
            ))}
            {numbers.length > 0 ? (
              <li className="hidden px-2 tabular-nums narrow:block">
                {`Page ${state.page}`}
              </li>
            ) : (
              <li className="px-2 tabular-nums" aria-current="page">
                {`Page ${state.page}`}
              </li>
            )}
            <li>
              <Step direction="next" state={state} navigation={navigation} />
            </li>
          </ul>
        </nav>
      </div>
    </div>
  )
}
