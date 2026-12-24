export async function writeClipboard(
  clipboard: Partial<Clipboard> | undefined,
  text: string
): Promise<void> {
  if (clipboard?.writeText === undefined) throw new Error("unavailable")
  await clipboard.writeText(text)
}
