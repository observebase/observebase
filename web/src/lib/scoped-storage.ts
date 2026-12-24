import { signedInPrincipalId } from "@/lib/auth"
import { workspaceKey } from "@/lib/workspace-base"

export function scopedKey(name: string): string | null {
  const id = signedInPrincipalId()
  if (id === undefined) return null
  return `${workspaceKey(name)}:${id}`
}
