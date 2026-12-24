import { BlockList, isIP } from "node:net"
import ranges from "../../../internal/egress/addresses.json" with { type: "json" }

export type Address = { address: string; family: number }

const familyOf = (family: number) => (family === 6 ? "ipv6" : "ipv4")

export function blockListOf(prefixes: string[]): BlockList {
  const list = new BlockList()
  for (const prefix of prefixes) {
    const [network = "", bits] = prefix.split("/")
    list.addSubnet(network, Number(bits), familyOf(isIP(network)))
  }
  return list
}

export function isIn(list: BlockList, { address, family }: Address): boolean {
  const [withoutZone = ""] = address.split("%")
  return list.check(withoutZone, familyOf(family))
}

export const notPublic: string[] = ranges.notPublic
export const neverDialed: string[] = [
  ...Object.values(ranges.metadata),
  ...ranges.neverDialed,
]
