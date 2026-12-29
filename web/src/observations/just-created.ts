let createdId: string | null = null

export function markCreated(observationId: string): void {
  createdId = observationId
}

export function takeCreated(observationId: string): boolean {
  const created = createdId === observationId
  if (created) createdId = null
  return created
}
