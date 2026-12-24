import { useQuery } from "@tanstack/react-query"
import { useRouter } from "@tanstack/react-router"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { objectKeys } from "@/api/keys"
import { StatusLabel } from "@/components/status-label"
import { appPath, base } from "@/lib/workspace-base"

import { threadLinksIn, type ThreadLink } from "./thread-link"

const cardStaleMs = 60_000

export function cardQuery(kind: "chat" | "thread", id: string) {
  return {
    queryKey: objectKeys.card(kind, id),
    queryFn: ({ signal }: { signal: AbortSignal }) =>
      api
        .GET("/objects/{kind}/card", {
          params: { path: { kind }, query: { id } },
          signal,
        })
        .then(unwrap),
    staleTime: cardStaleMs,
    retry: false,
  }
}

function ThreadLinkCard({ link }: { link: ThreadLink }) {
  const router = useRouter()
  const thread = useQuery(cardQuery("thread", link.id))
  const chatId = thread.data?.links.find((link) => link.kind === "chat")?.id
  const chat = useQuery({
    ...cardQuery("chat", chatId ?? ""),
    enabled: chatId !== undefined,
  })
  if (thread.data === undefined || thread.data.title === "") return null
  const resolved = thread.data.state.name === "resolved"
  return (
    <a
      href={appPath(link.path, base)}
      onClick={(event) => {
        if (
          event.button !== 0 ||
          event.metaKey ||
          event.ctrlKey ||
          event.shiftKey
        ) {
          return
        }
        event.preventDefault()
        void router.navigate({ href: link.path })
      }}
      className="mt-1.5 flex min-w-0 flex-col gap-0.5 rounded-card border border-border px-2.5 py-1.5 text-13 no-underline outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
        <span className="truncate">{chat.data?.title}</span>
        <StatusLabel tone={resolved ? "ok" : "none"}>
          {resolved ? "Resolved" : "Open"}
        </StatusLabel>
      </span>
      <span className="truncate">{thread.data.title}</span>
    </a>
  )
}

export function ThreadLinkCards({ body }: { body: string }) {
  const links = threadLinksIn(body, window.location.origin, base)
  if (links.length === 0) return null
  return (
    <div className="flex flex-col">
      {links.map((link) => (
        <ThreadLinkCard key={link.id} link={link} />
      ))}
    </div>
  )
}
