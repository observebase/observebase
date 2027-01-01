import { useMutation } from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, unwrap } from "@/api/errors"

export type Sent = "sent" | "readable"

export const sentText: Record<Sent, string> = {
  sent: "Request sent to Admins",
  readable: "You can read this datasource now",
}

export function sentOf(error: unknown): Sent | null {
  if (!(error instanceof ApiError)) return null
  if (error.code === "request_open") return "sent"
  if (error.code === "already_readable") return "readable"
  return null
}

export function useDatasourceAccessRequest(uid: string) {
  return useMutation({
    mutationFn: (text: string) =>
      api
        .POST("/datasources/{uid}/access-requests", {
          params: { path: { uid } },
          body: text.trim() === "" ? {} : { reason: text.trim() },
        })
        .then(unwrap),
  })
}

export function useCancelDatasourceAccessRequest() {
  return useMutation({
    mutationFn: (id: string) =>
      api
        .DELETE("/datasource-access-requests/{id}", {
          params: { path: { id } },
        })
        .then(unwrap),
  })
}
