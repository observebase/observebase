import { useCallback, useEffect, useLayoutEffect, useState } from "react"
import { createStore, useStore } from "zustand"

import {
  reduceSend,
  sendAt,
  sendIn,
  type PlacedSend,
  type SendEvent,
  type SendState,
} from "./send-state"
import type { Failure } from "./use-deliver"

export function newClientId(): string {
  return crypto.randomUUID()
}

export function usePlacedSend(key: string) {
  const [store] = useState(() =>
    createStore<PlacedSend>(() => sendAt(key, newClientId()))
  )
  const send = sendIn(useStore(store), key)
  const dispatch = useCallback(
    (event: SendEvent) =>
      store.setState(reduceSend(store.getState(), event), true),
    [store]
  )
  const sendNow = () => sendIn(store.getState(), key)
  useLayoutEffect(() => {
    dispatch({ type: "placed", place: key, clientId: newClientId() })
  }, [dispatch, key])
  useEffect(
    () => () =>
      dispatch({ type: "hold_cancelled", place: store.getState().place }),
    [dispatch, store]
  )
  return { store, send, dispatch, sendNow }
}

function failureOf(send: SendState, problem: string | null): Failure | null {
  if (send.status === "failed") return send.failure
  return problem === null ? null : { text: problem, invalid: true }
}

export function sendShown(send: SendState, problem: string | null = null) {
  return {
    failure: failureOf(send, problem),
    started:
      send.status === "started" || send.status === "opening"
        ? send.started
        : null,
    holding: send.status === "holding",
  }
}
