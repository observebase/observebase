type Added = { observationId: string; blockId: string }

let added: Added | null = null

export function markAdded(observationId: string, blockId: string): void {
  added = { observationId, blockId }
}

export function addedBlock(observationId: string): string | null {
  return added?.observationId === observationId ? added.blockId : null
}

export function clearAdded(): void {
  added = null
}
