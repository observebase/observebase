import { useId, useLayoutEffect } from "react"

import { clampWidth } from "./card-width"
import {
  claimRoom,
  claimRoomFirst,
  mostWidth,
  releaseRoom,
  sharedWidths,
  useRoomClaims,
} from "./panel-room"
import {
  dashboardColumnMin,
  sizeBounds,
  useAreaWidth,
  usePanelWidth,
  type PanelSize,
} from "./panel-width"

export function useDockRoom({
  frame,
  size,
  viewport,
  besideDashboard,
  claimsRoom,
}: {
  frame: HTMLElement | null
  size: PanelSize
  viewport: number
  besideDashboard: boolean
  claimsRoom: boolean
}) {
  const roomId = useId()
  const area = useAreaWidth(frame)
  const claims = useRoomClaims()
  const sharesRoom = claimsRoom && claims.some(({ id }) => id !== roomId)
  const alone = sizeBounds(size, area, besideDashboard ? dashboardColumnMin : 0)
  const bounds = sharesRoom
    ? {
        ...alone,
        max: Math.max(
          alone.min,
          Math.min(alone.max, mostWidth(area, claims, roomId))
        ),
      }
    : alone
  const remembered = usePanelWidth(size.kind, bounds)
  const wanted = clampWidth(remembered.width, bounds, viewport)
  const widths = sharedWidths(area, claims)
  const width = sharesRoom ? (widths.get(roomId) ?? wanted) : wanted
  const others = sharesRoom
    ? [...widths].reduce(
        (total, [id, other]) => (id === roomId ? total : total + other),
        0
      )
    : 0
  useLayoutEffect(() => {
    if (claimsRoom)
      claimRoom({ id: roomId, min: bounds.min, wanted, kind: size.kind })
  }, [claimsRoom, roomId, bounds.min, wanted, size.kind])
  useLayoutEffect(() => {
    if (!claimsRoom) return
    return () => releaseRoom(roomId)
  }, [claimsRoom, roomId])

  function resize(next: number) {
    claimRoomFirst(roomId)
    remembered.setWidth(next)
  }
  return { width, bounds, others, resize, storageKey: remembered.storageKey }
}
