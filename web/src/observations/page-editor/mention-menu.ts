import { Extension } from "@tiptap/core"
import { Suggestion, type SuggestionProps } from "@tiptap/suggestion"

import { observerAgent, type MentionOption } from "@/comments/mentions"

export type MentionSearch = {
  query: string
  place: () => DOMRect | null
  pick: (option: MentionOption) => void
}

type Props = SuggestionProps<never, MentionOption>

const observerToken = `@${observerAgent.kind}`

export class MentionMenu {
  private onKey: ((event: KeyboardEvent) => boolean) | null = null
  private search: MentionSearch | null = null
  private readonly listeners = new Set<() => void>()

  readonly subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => {
      this.listeners.delete(listener)
    }
  }

  readonly current = (): MentionSearch | null => this.search

  readonly extension: Extension

  constructor() {
    const hide = () => this.show(null)
    const key = (event: KeyboardEvent) => this.onKey?.(event) ?? false
    const show = ({ query, clientRect, command }: Props) => {
      this.show({
        query,
        place: () => clientRect?.() ?? null,
        pick: command,
      })
    }
    this.extension = Extension.create({
      name: "mentionMenu",
      addProseMirrorPlugins() {
        return [
          Suggestion<never, MentionOption>({
            editor: this.editor,
            char: "@",
            decorationClass: "text-primary",
            allow: ({ state, range }) =>
              state.doc.resolve(range.from).parent.type.spec.code !== true,
            command: ({ editor, range, props }) => {
              editor
                .chain()
                .focus()
                .insertContentAt(range, [
                  props.token === observerToken
                    ? { type: "text", text: props.token }
                    : {
                        type: "mention",
                        attrs: { name: nameIn(props), token: props.token },
                      },
                  { type: "text", text: " " },
                ])
                .run()
            },
            render: () => ({
              onStart: show,
              onUpdate: show,
              onExit: hide,
              onKeyDown: ({ event }) => key(event),
            }),
          }),
        ]
      },
    })
  }

  readonly answerKeysWith = (onKey: (event: KeyboardEvent) => boolean) => {
    this.onKey = onKey
    return () => {
      this.onKey = null
    }
  }

  private show(search: MentionSearch | null) {
    this.search = search
    for (const listener of this.listeners) listener()
  }
}

function nameIn({ token }: MentionOption): string {
  return token.slice(2, token.indexOf("]("))
}
