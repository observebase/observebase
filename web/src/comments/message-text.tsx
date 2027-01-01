import { useEffect, useRef, useState, type ReactNode } from "react"
import type { QueryKey } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { EllipsisIcon, PencilIcon, Trash2Icon } from "lucide-react"

import { EntryBody } from "@/activity/entry-frame"
import type { components } from "@/api/schema.gen"
import { CopyMessage } from "@/chat/copy-message"
import { messageActionClass } from "@/chat/message-action-class"
import { MessageToolbar } from "@/chat/message-toolbar"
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

type ShownMessage = {
  id: string
  body: string
  created_at: string
  actor: components["schemas"]["Actor"]
  mentions: readonly Mention[]
  can_edit: boolean
  can_delete: boolean
}

function DeleteMenu({
  message,
  root,
  queryKey,
}: {
  message: ShownMessage
  root: boolean
  queryKey: QueryKey
}) {
  const [deleting, setDeleting] = useState(false)
  const button = useRef<HTMLButtonElement>(null)
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          ref={button}
          render={
            <Button
              type="button"
              size="icon-sm"
              aria-label={root ? "Thread actions" : "Comment actions"}
              title="More"
              className={messageActionClass}
            />
          }
        >
          <EllipsisIcon aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuItem
            variant="destructive"
            onClick={() => setDeleting(true)}
          >
            <Trash2Icon aria-hidden="true" />
            Delete
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <DeleteMessageDialog
        open={deleting}
        onOpenChange={setDeleting}
        messageId={message.id}
        wholeThread={root}
        queryKey={queryKey}
        finalFocus={button}
      />
    </>
  )
}

function SaidText({
  message,
  folded,
}: {
  message: ShownMessage
  folded: boolean
}) {
  const markdown = !folded
  const byUser = writtenByUser(message.actor)
  const byObserver = isObserverActor(message.actor)
  const chat =
    folded || !byObserver
      ? null
      : chatAnswerLink(message.body, message.actor.run_id)
  return (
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
        showsAddresses={!byUser && !byObserver}
      />
      {markdown && byUser ? <ThreadLinkCards body={message.body} /> : null}
      {chat === null ? null : (
        <Link {...runLink(chat.runId)} className="underline underline-offset-2">
          {chat.label}
        </Link>
      )}
    </EntryBody>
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
  own = false,
  copies = message.body,
  firstTools,
  moreTools,
}: {
  message: ShownMessage
  users: readonly MentionUser[]
  target: string | null
  queryKey: QueryKey
  root?: boolean
  folded?: boolean
  bodyHidden?: boolean
  own?: boolean
  copies?: string | undefined
  firstTools?: ReactNode
  moreTools?: ReactNode
}) {
  const [editing, setEditing] = useState(false)
  const editButton = useRef<HTMLButtonElement>(null)
  const refocus = useRef(false)

  useEffect(() => {
    if (editing || !refocus.current) return
    refocus.current = false
    editButton.current?.focus()
  }, [editing])

  if (folded) return <SaidText message={message} folded />
  if (editing) {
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
  return (
    <>
      {bodyHidden ? null : <SaidText message={message} folded={false} />}
      <MessageToolbar at={message.created_at} over={own ? "bubble" : "byline"}>
        {firstTools}
        <CopyMessage body={copies} />
        {message.can_edit ? (
          <Button
            ref={editButton}
            type="button"
            size="icon-sm"
            aria-label="Edit"
            title="Edit"
            className={messageActionClass}
            onClick={() => setEditing(true)}
          >
            <PencilIcon aria-hidden="true" />
          </Button>
        ) : null}
        {moreTools}
        {message.can_delete ? (
          <DeleteMenu message={message} root={root} queryKey={queryKey} />
        ) : null}
      </MessageToolbar>
    </>
  )
}
