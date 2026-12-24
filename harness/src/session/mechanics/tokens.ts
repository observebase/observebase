const bytesPerToken = 3.2

export function estimateTokens(texts: readonly string[]): number {
  let bytes = 0
  for (const text of texts) {
    bytes += Buffer.byteLength(text)
  }
  return Math.ceil(bytes / bytesPerToken)
}
