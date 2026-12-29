import { uniqueKey } from "@/panels/frames"

export function keyed<Item>(
  items: readonly Item[],
  identity: (item: Item) => string
): { key: string; item: Item }[] {
  const seen = new Map<string, number>()
  return items.map((item) => ({ key: uniqueKey(seen, identity(item)), item }))
}
