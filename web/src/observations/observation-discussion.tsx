import { useMemo } from "react"
import { useQueries, useQuery } from "@tanstack/react-query"

import { RequestCommentAccess } from "@/access/request-comment-access"
import { EntryAction } from "@/activity/entry-frame"
import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { observationKeys } from "@/api/keys"
import { useDatasources } from "@/datasources/queries"
import { foldersQuery } from "@/folders/queries"
import { DiscussionFeed } from "@/discussion/discussion"
import type { FeedKeeper } from "@/lib/feed-place"

import { snapshotIdOf, snapshotQuery } from "./blocks/block-data"
import {
  blockSubject,
  changeEventTypes,
  observationChanges,
} from "./discussion-changes"
import { AddToPage } from "./add-to-page"
import type { AskedAbout } from "./asked-about"
import type { Block, Observation } from "./queries"
import { actorText } from "@/lib/author"

const changeEventLimit = 100
const changeEventPages = 5

type Props = {
  observation: Observation
  folderTitle: string
  personal: boolean
  canAdd: boolean
  canEdit: boolean
  focusedThreadId?: string | undefined
  draft: { value: string; onChange: (text: string) => void }
  composerFocus: { wanted: boolean; onFocused: () => void }
  about: AskedAbout | null
  onAboutRemoved: () => void
  onShowBlock: (blockId: string) => void
  onAdded: (blockId: string) => void
  onOpenThread: (threadId: string) => void
  onHoverThread: (threadId: string | null) => void
  onShowWords: (threadId: string) => void
  place: FeedKeeper
}

type FrozenPanel = { id: string; panel: { [key: string]: unknown } }

function snapshotTitlesOf(
  results: readonly { data?: FrozenPanel | undefined }[]
): ReadonlyMap<string, string> {
  const titles = new Map<string, string>()
  for (const { data } of results) {
    const title = data?.panel.title
    if (
      data !== undefined &&
      typeof title === "string" &&
      title.trim() !== ""
    ) {
      titles.set(data.id, title)
    }
  }
  return titles
}

function useSnapshotTitles(blocks: readonly Block[]) {
  const ids = blocks.flatMap((block) => snapshotIdOf(block) ?? [])
  return useQueries({
    queries: ids.map(snapshotQuery),
    combine: snapshotTitlesOf,
  })
}

function titlesById(
  folders: readonly { id: string; title: string }[]
): ReadonlyMap<string, string> {
  return new Map(folders.map((folder) => [folder.id, folder.title]))
}

function useChangeEvents(observation: Observation) {
  return useQuery({
    queryKey: observationKeys.changes(observation.id, observation.updated_at),
    queryFn: async ({ signal }) => {
      const events = []
      let cursor: string | undefined
      for (let page = 0; page < changeEventPages; page++) {
        const body = await api
          .GET("/activity", {
            params: {
              query: {
                observation_id: observation.id,
                type: [...changeEventTypes],
                limit: changeEventLimit,
                ...(cursor === undefined ? {} : { cursor }),
              },
            },
            signal,
          })
          .then(unwrap)
        events.push(...body.activity)
        if (body.next_cursor === null) break
        cursor = body.next_cursor
      }
      return events
    },
    placeholderData: (previous) => previous,
    staleTime: Infinity,
  })
}

export function ObservationDiscussion({
  observation,
  folderTitle,
  personal,
  canAdd,
  canEdit,
  focusedThreadId,
  draft,
  composerFocus,
  about,
  onAboutRemoved,
  onShowBlock,
  onAdded,
  onOpenThread,
  onHoverThread,
  onShowWords,
  place,
}: Props) {
  const datasources = useDatasources()
  const events = useChangeEvents(observation)
  const snapshotTitles = useSnapshotTitles(observation.blocks ?? [])
  const folderTitles = useQuery({ ...foldersQuery(), select: titlesById })
  const entries = useMemo(
    () =>
      observationChanges(observation, {
        folderTitle,
        ...(folderTitles.data === undefined
          ? {}
          : { folderTitles: folderTitles.data }),
        datasources: datasources.data ?? [],
        events: events.data ?? [],
        snapshotTitles,
      }),
    [
      observation,
      folderTitle,
      folderTitles.data,
      datasources.data,
      events.data,
      snapshotTitles,
    ]
  )
  const blocks = useMemo(
    () =>
      (observation.blocks ?? [])
        .toSorted((a, b) => a.position - b.position)
        .map((block) => ({
          id: block.id,
          title: blockSubject(block, snapshotTitles),
        })),
    [observation.blocks, snapshotTitles]
  )
  return (
    <DiscussionFeed
      draft={draft}
      focus={composerFocus}
      onlyYou={personal}
      target={`observation:${observation.id}`}
      emptyText="No messages yet"
      changes={{ entries, onSelect: onShowBlock }}
      blocks={{
        items: blocks,
        onShow: onShowBlock,
        thread: { onOpen: onOpenThread, onHover: onHoverThread, onShowWords },
      }}
      focusedThreadId={focusedThreadId}
      openThreadId={focusedThreadId}
      place={place}
      {...(about === null
        ? {}
        : {
            about: {
              label: about.label,
              target: {
                blockId: about.blockId,
                ...(about.anchor === undefined ? {} : { anchor: about.anchor }),
              },
              onRemove: onAboutRemoved,
            },
          })}
      readOnlyAction={
        <RequestCommentAccess
          object={{ kind: "observation", id: observation.id }}
        />
      }
      messageActions={(message, { reply }) =>
        reply === null && !canAdd ? undefined : (
          <>
            {reply === null ? null : (
              <EntryAction
                icon={null}
                aria-label={`Reply to ${actorText(message.actor)}`}
                onClick={reply}
              >
                Reply
              </EntryAction>
            )}
            {canAdd ? (
              <AddToPage
                observationId={observation.id}
                message={message}
                canEdit={canEdit}
                onAdded={onAdded}
              />
            ) : null}
          </>
        )
      }
    />
  )
}
