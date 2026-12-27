import { gunzipSync, gzipSync } from "node:zlib"
import { z } from "zod"
import type { ModelSettings } from "../protocol"

export const maxConversationBytes = 1 << 20
const maxUnpackedBytes = 64 << 20

type Model = Pick<ModelSettings, "provider" | "model">

const savedShape = z.object({
  version: z.literal(1),
  provider: z.string(),
  model: z.string(),
  state: z.unknown(),
})

export function packConversation(
  { provider, model }: Model,
  state: unknown,
  limit = maxConversationBytes
): string | undefined {
  const saved: z.input<typeof savedShape> = {
    version: 1,
    provider,
    model,
    state,
  }
  const packed = gzipSync(JSON.stringify(saved))
  return packed.length > limit ? undefined : packed.toString("base64")
}

export function unpackConversation(
  { provider, model }: Model,
  packed: string
): unknown {
  let raw: unknown
  try {
    raw = JSON.parse(
      gunzipSync(Buffer.from(packed, "base64"), {
        maxOutputLength: maxUnpackedBytes,
      }).toString()
    )
  } catch {
    return undefined
  }
  const saved = savedShape.safeParse(raw)
  return saved.success &&
    saved.data.provider === provider &&
    saved.data.model === model
    ? saved.data.state
    : undefined
}
