const dragSlop = 8
const dismissDistance = 96
const dismissShare = 0.25

export function sheetDrag(startY: number, y: number): number {
  return Math.max(0, y - startY)
}

export function sheetDragStarts(distance: number): boolean {
  return distance > dragSlop
}

export function sheetDismisses(distance: number, height: number): boolean {
  return distance >= Math.min(dismissDistance, height * dismissShare)
}
