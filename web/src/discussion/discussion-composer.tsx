import {
  useEffect,
  type ComponentProps,
  type ReactNode,
  type RefObject,
} from "react"

import type {
  Message,
  ThreadWithMessages,
  useThreads,
} from "@/comments/thread-queries"
import { RoleNote } from "@/components/role-note"
import type { useCommentAsk } from "@/conversation/comment-ask"
import { Composer } from "@/conversation/composer"
import { composerChipSelectClass } from "@/conversation/composer-parts"
import type { SpotTarget } from "@/conversation/send-plan"
import type { ComposerModel } from "@/conversation/use-composer"
import { actorText } from "@/lib/author"
import { cn } from "@/lib/utils"
import type { TextField } from "@/message-field/text-field"

import { BlockSelect } from "./block-select"
import type { DiscussionBlocks } from "./discussion-message"
import type { BlockRef } from "./discussion-model"

export type ComposerAbout = {
  target: SpotTarget
  label: string
  onRemove: () => void
}

export type WantedFocus = { wanted: boolean; onFocused: () => void }

const readOnlyText =
  "You can read this discussion. Users who can comment write here."

export function disabledReasonOf(
  { isPending, isError }: ReturnType<typeof useThreads>,
  canWrite: boolean
): string | null {
  if (isPending) return "Loading the discussion"
  if (isError) return "The discussion is not loaded"
  return canWrite ? null : readOnlyText
}

export function commentThreadOf(
  posting: ThreadWithMessages | null
): Parameters<typeof useCommentAsk>[2] {
  if (posting === null) return null
  const { id, agent, agent_off } = posting.thread
  return { id, agent, agentOff: agent_off }
}

export function spotOf({
  isReplying,
  about,
  anchor,
  onDashboard,
}: {
  isReplying: boolean
  about: SpotTarget | undefined
  anchor: string | null
  onDashboard: boolean
}): SpotTarget | undefined {
  if (!isReplying && about !== undefined) return about
  if (anchor === null) return undefined
  if (!onDashboard) return { blockId: anchor }
  return isReplying ? undefined : { panelId: anchor }
}

export function useWantedFocus(
  field: RefObject<TextField | null>,
  focus: WantedFocus | undefined,
  isEnabled: boolean
) {
  const isWanted = focus?.wanted === true
  const onFocused = focus?.onFocused
  useEffect(() => {
    const element = field.current
    if (!isWanted || !isEnabled || element === null) return
    element.focus()
    element.setSelectionRange(element.value.length, element.value.length)
    onFocused?.()
  }, [isWanted, isEnabled, onFocused, field])
}

export function ReadOnlyNote({
  notice,
  action,
}: {
  notice: ReactNode
  action: ReactNode
}) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-2">
      <div className="min-w-0 flex-[1_1_16rem]">
        {notice ?? <RoleNote>{readOnlyText}</RoleNote>}
      </div>
      {action}
    </div>
  )
}

export function FeedComposer({
  model,
  replying,
  onStopReplying,
  about,
  anchored,
  blocks,
  ...rest
}: Pick<
  ComponentProps<typeof Composer>,
  "onlyYou" | "notice" | "disabledReason" | "runShown"
> & {
  model: ComposerModel
  replying: Message | null
  onStopReplying: () => void
  about: ComposerAbout | undefined
  anchored: BlockRef | undefined
  blocks: DiscussionBlocks | undefined
}) {
  const label = replying === null ? "Write a comment" : "Reply in this thread"
  const aboutChips =
    about === undefined
      ? []
      : [
          {
            id: "about",
            label: `About ${about.label}`,
            removeLabel: "Write about the whole page",
            onRemove: () => {
              about.onRemove()
              model.field.current?.focus()
            },
          },
        ]
  return (
    <Composer
      {...rest}
      model={model}
      size="comment"
      label={label}
      placeholder={label}
      context={replying === null ? anchored?.title : undefined}
      contextChips={
        replying === null
          ? aboutChips
          : [
              {
                id: "replying",
                label: `Replying to ${actorText(replying.actor)}`,
                removeLabel: "Stop replying",
                onRemove: () => {
                  onStopReplying()
                  model.field.current?.focus()
                },
              },
            ]
      }
      chips={
        blocks?.onAnchorChange === undefined ? undefined : (
          <BlockSelect
            label="Write on"
            noneLabel={blocks.noneLabel ?? "On the whole page"}
            optionPrefix="On "
            blocks={blocks.items}
            value={anchored?.id ?? null}
            onChange={blocks.onAnchorChange}
            className={cn("max-w-full min-w-0", composerChipSelectClass)}
          />
        )
      }
    />
  )
}
