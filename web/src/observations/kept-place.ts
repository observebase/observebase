type KeptPlace = { observationId: string; position: number }

let kept: KeptPlace | null = null

export function keepPlace(
  observationId: string,
  position: number | undefined
): void {
  kept = position === undefined ? null : { observationId, position }
}

export function keptPlace(observationId: string): number | undefined {
  return kept?.observationId === observationId ? kept.position : undefined
}

export function forgetPlace(): void {
  kept = null
}
