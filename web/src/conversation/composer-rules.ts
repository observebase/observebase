import type { Place } from "./delivery"

export type ComposerOffers = {
  writesTo: "agent" | "people"
  otherAgents: boolean
  modelChoice: boolean
  savedPrompts: boolean
  thingsAndTimes: boolean
  mentions: boolean
  emptySendExplains: boolean
}

const privateChat: ComposerOffers = {
  writesTo: "agent",
  otherAgents: true,
  modelChoice: true,
  savedPrompts: true,
  thingsAndTimes: true,
  mentions: false,
  emptySendExplains: true,
}

const discussion: ComposerOffers = {
  writesTo: "people",
  otherAgents: true,
  modelChoice: true,
  savedPrompts: false,
  thingsAndTimes: true,
  mentions: true,
  emptySendExplains: false,
}

const describedAgent: ComposerOffers = {
  writesTo: "agent",
  otherAgents: false,
  modelChoice: false,
  savedPrompts: false,
  thingsAndTimes: false,
  mentions: false,
  emptySendExplains: true,
}

export function composerOffers(place: Place): ComposerOffers {
  switch (place.kind) {
    case "chat":
      return privateChat
    case "thread":
      return discussion
    case "canvas":
      return place.tool === "ask" ? privateChat : discussion
    case "studio":
      return describedAgent
  }
}
