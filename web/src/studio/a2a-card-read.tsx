import { useMutation } from "@tanstack/react-query"
import { CheckIcon, LoaderCircleIcon, NetworkIcon } from "lucide-react"

import { api } from "@/api/client"
import { problemText, unwrap } from "@/api/errors"
import { Badge } from "@/components/ui/badge"

import {
  a2aProblems,
  cardMeta,
  readCardBody,
  type A2ACardPreview,
  type A2AForm,
} from "./a2a"

type CardInput = Pick<A2AForm, "cardUrl" | "allowPrivate">

type CardRead = {
  card: A2ACardPreview | undefined
  error: string | null
  reading: boolean
  attempted: boolean
  read: (input: CardInput) => void
  clear: () => void
}

export function useCardRead(): CardRead {
  const mutation = useMutation({
    mutationFn: (input: CardInput) =>
      api
        .POST("/custom-agents/a2a-card", { body: readCardBody(input) })
        .then(unwrap),
    gcTime: 0,
  })
  const attempted = !mutation.isIdle
  return {
    card: mutation.data,
    error: mutation.isError ? problemText(mutation.error, a2aProblems) : null,
    reading: mutation.isPending,
    attempted,
    read: (input) => {
      const same =
        mutation.isSuccess &&
        mutation.variables.cardUrl === input.cardUrl &&
        mutation.variables.allowPrivate === input.allowPrivate
      if (!same && input.cardUrl.trim() !== "") mutation.mutate(input)
    },
    clear: mutation.reset,
  }
}

export function A2ACardRead({ read }: { read: CardRead }) {
  if (read.reading) {
    return (
      <p
        role="status"
        className="flex items-center gap-2 text-13 text-muted-foreground"
      >
        <LoaderCircleIcon
          aria-hidden="true"
          className="size-3.5 motion-safe:animate-spin"
        />
        Reading the card
      </p>
    )
  }
  const card = read.card
  if (card === undefined) return null
  return (
    <section
      aria-label={`${card.name} card`}
      className="flex flex-col gap-2 rounded-card bg-muted p-3 text-13"
    >
      <div className="flex items-center gap-2.5">
        <NetworkIcon aria-hidden="true" className="size-[18px] flex-none" />
        <div className="min-w-0">
          <div className="font-semibold wrap-anywhere">{card.name}</div>
          <div className="text-xs text-muted-foreground">{cardMeta(card)}</div>
        </div>
        <Badge variant="ok" className="ml-auto">
          <CheckIcon aria-hidden="true" />
          Card read
        </Badge>
      </div>
      {card.skills.length === 0 ? null : (
        <ul aria-label="Skills" className="flex flex-wrap gap-1.5">
          {card.skills.map((skill) => (
            <li key={skill.id}>
              <Badge variant="outline" title={skill.description || undefined}>
                {skill.name || skill.id}
              </Badge>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
