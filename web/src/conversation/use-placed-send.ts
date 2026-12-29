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

export function sendShown(send: SendState) {
  return {
    failure: send.status === "failed" ? send.failure : null,
    started:
      send.status === "started" || send.status === "opening"
        ? send.started
        : null,
    holding: send.status === "holding",
  }
}
