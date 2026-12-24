import { toast } from "sonner"

import {
  settleChange,
  showUnsaved,
  unsavedChange,
  type PreferenceChange,
} from "@/lib/preferences"

import { api } from "./client"
import { problemText, unwrap } from "./errors"

let sending = false

export async function savePreferences(change: PreferenceChange) {
  showUnsaved(change)
  if (sending) return
  sending = true
  for (let next = unsavedChange(); next !== null; next = unsavedChange()) {
    await send(next)
  }
  sending = false
}

async function send(change: PreferenceChange) {
  try {
    const stored = await api
      .PATCH("/me/preferences", { body: change, keepalive: true })
      .then(unwrap)
    settleChange(change, stored)
  } catch (error) {
    settleChange(change)
    toast.error(problemText(error))
  }
}
