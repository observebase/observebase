import { useRef } from "react"
import { Link } from "@tanstack/react-router"
import { ChevronDownIcon } from "lucide-react"

import { useServerOffers } from "@/api/me"
import { AuthorMark } from "@/components/author-mark"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"
import type { TextFieldRef } from "@/message-field/text-field"

import { markOfResponder, responderOf, type Responder } from "./responder"
import type { ResponderState } from "./use-responder"

const connectAgentText = "Connect an agent"
const chooseAgentText = "Choose who answers"

function ResponderMark({ responder }: { responder: Responder }) {
  return <AuthorMark mark={markOfResponder(responder)} size={20} />
}

function ConnectLink() {
  if (!useServerOffers().mcp_server) return null
  return (
    <Link
      to="/agents"
      search={{ connect: "1" }}
      className="rounded-chip px-1.5 text-xs text-foreground underline underline-offset-3 outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      {connectAgentText}
    </Link>
  )
}

function LoadFailed({ onRetry }: { onRetry: () => void }) {
  return (
    <span role="status" className="flex items-center gap-1.5 text-xs">
      {couldNotLoad("who answers")}
      <Button type="button" variant="outline" size="xs" onClick={onRetry}>
        Retry
      </Button>
    </span>
  )
}

function ResponderItems({
  state,
  label,
  field,
}: {
  state: ResponderState
  label: string
  field: TextFieldRef | undefined
}) {
  const chose = useRef(false)
  const { current, groups, choose } = state
  const value = current?.id ?? ""
  return (
    <DropdownMenuContent
      side="top"
      align="start"
      aria-label={label}
      className="w-72"
      finalFocus={() => (chose.current ? (field?.current ?? true) : true)}
    >
      <DropdownMenuRadioGroup
        value={value}
        onValueChange={(id) => {
          chose.current = true
          for (const group of groups) {
            const option = group.options.find((one) => one.agent.id === id)
            if (option !== undefined) choose(option.agent)
          }
        }}
      >
        {groups.map((group) => (
          <DropdownMenuGroup key={group.kind}>
            <DropdownMenuLabel>{group.label}</DropdownMenuLabel>
            {group.options.map((option) => (
              <DropdownMenuRadioItem
                key={option.agent.id}
                value={option.agent.id}
                closeOnClick
                className="rounded-control text-13"
              >
                <ResponderMark responder={responderOf(option.agent)} />
                <span className="flex-1 truncate">{option.agent.name}</span>
                {option.detail === "" ? null : (
                  <span className="text-xs text-muted-foreground">
                    {option.detail}
                  </span>
                )}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuGroup>
        ))}
      </DropdownMenuRadioGroup>
    </DropdownMenuContent>
  )
}

type PickerProps = {
  state: ResponderState
  field?: TextFieldRef
  variant: "line" | "comment"
}

function ResponderMenu({ state, field, variant }: PickerProps) {
  const { current } = state
  const comment = variant === "comment"
  const name = current?.name ?? null
  const label =
    name === null
      ? chooseAgentText
      : comment
        ? `Agent: ${name}. Choose another agent`
        : `Who answers: ${name}`
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={label}
        className={cn(
          "flex min-w-0 items-center gap-1.5 rounded-chip outline-none focus-visible:ring-2 focus-visible:ring-ring",
          comment ? "text-13" : "text-xs",
          comment && "h-7 px-1 text-inherit hover:bg-muted",
          !comment && "h-7 px-1.5 text-muted-foreground hover:text-foreground"
        )}
      >
        {current === null || !comment ? null : (
          <ResponderMark responder={current} />
        )}
        <span
          className={cn(
            "truncate",
            comment && "font-medium",
            comment && current !== null && "narrow:sr-only"
          )}
        >
          {name ?? chooseAgentText}
        </span>
        <ChevronDownIcon aria-hidden="true" className="size-3 flex-none" />
      </DropdownMenuTrigger>
      <ResponderItems
        state={state}
        field={field}
        label={comment ? "Which agent answers" : "Who answers this chat"}
      />
    </DropdownMenu>
  )
}

export function ResponderPicker(props: PickerProps) {
  const { state } = props
  const { current, groups } = state
  if (state.resolving) return null
  if (state.failed) return <LoadFailed onRetry={state.retry} />
  if (groups.length > 0 && !state.locked) return <ResponderMenu {...props} />
  if (current === null) return <ConnectLink />
  return (
    <span className="flex items-center gap-1.5">
      <ResponderMark responder={current} />
      {current.name}
    </span>
  )
}
