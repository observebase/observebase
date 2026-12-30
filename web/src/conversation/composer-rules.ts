import type { Place } from "./delivery"

export type ComposerOffers = {
  writesTo: "agent" | "people"
  savedPrompts: boolean
  mentions: boolean
  emptySendExplains: boolean
}

const privateChat: ComposerOffers = {
  writesTo: "agent",
  savedPrompts: true,
  mentions: false,
  emptySendExplains: true,
}

const discussion: ComposerOffers = {
  writesTo: "people",
  savedPrompts: false,
  mentions: true,
  emptySendExplains: false,
}

export function composerOffers(place: Place): ComposerOffers {
  switch (place.kind) {
    case "chat":
      return privateChat
    case "thread":
      return discussion
    case "canvas":
      return place.tool === "ask" ? privateChat : discussion
  }
}
