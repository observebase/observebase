import { useEffect, useRef, useState, type ReactNode } from "react"
import type { QueryKey } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { EllipsisIcon, PencilIcon, Trash2Icon } from "lucide-react"

import { EntryBody } from "@/activity/entry-frame"
import type { components } from "@/api/schema.gen"
import {
  floatingActionsClass,
  shownOnHoverClass,
} from "@/chat/message-action-class"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { isObserverActor } from "@/lib/author"
import { cn } from "@/lib/utils"
import { runLink } from "@/lib/links"

import { chatAnswerLink } from "./chat-answer-link"
import { DeleteMessageDialog } from "./delete-message-dialog"
import { EditMessageForm } from "./edit-message-form"
import { MessageBody } from "./message-body"
import { ThreadLinkCards } from "./thread-link-card"
import type { MentionUser } from "./mentions"

type Mention = components["schemas"]["Mention"]

function writtenByUser(actor: components["schemas"]["Actor"]): boolean {
  return (
    actor.kind === "user" && actor.run_id === null && actor.origin !== "mcp"
  )
}

export function MessageText({
  message,
  users,
  target,
  queryKey,
  root = false,
  folded = false,
  bodyHidden = false,
  tools,
}: {
  message: {
    id: string
    body: string
    actor: components["schemas"]["Actor"]
    mentions: readonly Mention[]
    can_edit: boolean
    can_delete: boolean
  }
  users: readonly MentionUser[]
  target: string | null
  queryKey: QueryKey
  root?: boolean
  folded?: boolean
  bodyHidden?: boolean
  tools?: ReactNode
}) {
  const [editing, setEditing] = useState(false)
  const [deleting, setDeleting] = useState(false)
  const menuButton = useRef<HTMLButtonElement>(null)
  const refocus = useRef(false)

  useEffect(() => {
    if (editing || !refocus.current) return
    refocus.current = false
    menuButton.current?.focus()
  }, [editing])

  if (editing && !folded) {
    return (
      <EditMessageForm
        message={message}
        users={users}
        target={target}
        queryKey={queryKey}
        onClose={() => {
          refocus.current = true
          setEditing(false)
        }}
      />
    )
  }
  const markdown = !folded
  const byUser = writtenByUser(message.actor)
  const chat =
    folded || !isObserverActor(message.actor)
      ? null
      : chatAnswerLink(message.body, message.actor.run_id)
  const menu = (message.can_edit || message.can_delete) && !folded
  const menuTool = menu ? (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          ref={menuButton}
          render={
            <Button
              type="button"
              size="icon-xs"
              aria-label={root ? "Thread actions" : "Comment actions"}
              className={cn(
                "flex-none text-muted-foreground hover:text-foreground",
                bodyHidden && "bg-card",
                tools === undefined && [
                  "-mt-0.5 group-data-own/message:absolute group-data-own/message:top-0 group-data-own/message:-left-10",
                  shownOnHoverClass,
                ]
              )}
            />
          }
        >
          <EllipsisIcon aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {message.can_edit ? (
            <DropdownMenuItem onClick={() => setEditing(true)}>
              <PencilIcon aria-hidden="true" />
              Edit
            </DropdownMenuItem>
          ) : null}
          {message.can_delete ? (
            <DropdownMenuItem
              variant="destructive"
              onClick={() => setDeleting(true)}
            >
              <Trash2Icon aria-hidden="true" />
              Delete
            </DropdownMenuItem>
          ) : null}
        </DropdownMenuContent>
      </DropdownMenu>
      <DeleteMessageDialog
        open={deleting}
        onOpenChange={setDeleting}
        messageId={message.id}
        wholeThread={root}
        queryKey={queryKey}
        finalFocus={menuButton}
      />
    </>
  ) : null
  const toolbar =
    tools === undefined || folded ? null : (
      <div
        role="toolbar"
        aria-label="Message actions"
        className={floatingActionsClass}
      >
        {tools}
        {menuTool}
      </div>
    )
  if (bodyHidden && toolbar !== null) return toolbar
  if (bodyHidden && !menu) return null
  return (
    <div
      className={cn(
        "flex items-start gap-1",
        bodyHidden && "z-10 h-0",
        tools === undefined && "relative"
      )}
    >
      {bodyHidden ? (
        <span className="flex-1" />
      ) : (
        <EntryBody
          className={cn(
            "min-w-0 flex-1",
            markdown && "whitespace-normal",
            folded && "line-clamp-1 text-muted-foreground"
          )}
        >
          <MessageBody
            body={chat === null ? message.body : chat.before}
            mentions={message.mentions}
            markdown={markdown}
            showsAddresses={!byUser && !isObserverActor(message.actor)}
          />
          {markdown && byUser ? <ThreadLinkCards body={message.body} /> : null}
          {chat === null ? null : (
            <Link
              {...runLink(chat.runId)}
              className="underline underline-offset-2"
            >
              {chat.label}
            </Link>
          )}
        </EntryBody>
      )}
      {toolbar ?? menuTool}
    </div>
  )
}
