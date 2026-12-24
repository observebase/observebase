import { isRecord } from "@/lib/parse"

type Position = readonly number[]
type Arcs = readonly number[]

type Geometry = {
  id?: string | number
  properties?: Record<string, unknown>
} & (
  | { type: "Polygon"; arcs: readonly Arcs[] }
  | { type: "MultiPolygon"; arcs: readonly (readonly Arcs[])[] }
)

export type Topology = {
  type: "Topology"
  transform: { scale: Position; translate: Position }
  arcs: readonly (readonly Position[])[]
  objects: Record<
    string,
    { type: "GeometryCollection"; geometries: readonly Geometry[] } | undefined
  >
}

export function isTopology(value: unknown): value is Topology {
  return (
    isRecord(value) &&
    value.type === "Topology" &&
    isRecord(value.transform) &&
    Array.isArray(value.transform.scale) &&
    Array.isArray(value.transform.translate) &&
    isRecord(value.objects) &&
    Array.isArray(value.arcs)
  )
}

function geometries(topology: Topology, name: string): readonly Geometry[] {
  const object = topology.objects[name]
  if (object === undefined) throw new TypeError(`no object ${name}`)
  return object.geometries
}

function unsigned(index: number): number {
  return index < 0 ? ~index : index
}

function arcAt(topology: Topology, index: number): readonly Position[] {
  const arc = topology.arcs[unsigned(index)]
  if (arc === undefined) throw new RangeError(`no arc ${index}`)
  return arc
}

function decodeArc(topology: Topology, index: number): number[][] {
  const [kx = 0, ky = 0] = topology.transform.scale
  const [dx = 0, dy = 0] = topology.transform.translate
  let x = 0
  let y = 0
  const points = arcAt(topology, index).map(([stepX = 0, stepY = 0]) => {
    x += stepX
    y += stepY
    return [x * kx + dx, y * ky + dy]
  })
  return index < 0 ? points.reverse() : points
}

function line(topology: Topology, arcs: Arcs): number[][] {
  const points: number[][] = []
  for (const index of arcs) {
    if (points.length > 0) points.pop()
    points.push(...decodeArc(topology, index))
  }
  return points
}

function ring(topology: Topology, arcs: Arcs): number[][] {
  const points = line(topology, arcs)
  const [first] = points
  while (first !== undefined && points.length < 4) points.push(first)
  return points
}

function polygon(topology: Topology, rings: readonly Arcs[]) {
  return rings.map((arcs) => ring(topology, arcs))
}

function decode(topology: Topology, geometry: Geometry) {
  return geometry.type === "Polygon"
    ? { type: geometry.type, coordinates: polygon(topology, geometry.arcs) }
    : {
        type: geometry.type,
        coordinates: geometry.arcs.map((rings) => polygon(topology, rings)),
      }
}

export function feature(topology: Topology, name: string) {
  return {
    type: "FeatureCollection",
    features: geometries(topology, name).map((geometry) => ({
      type: "Feature",
      ...(geometry.id === undefined ? {} : { id: geometry.id }),
      properties: geometry.properties ?? {},
      geometry: decode(topology, geometry),
    })),
  }
}

function eachArcOnce(objects: readonly Geometry[]): number[] {
  const first = new Map<number, number>()
  for (const geometry of objects) {
    const rings =
      geometry.type === "Polygon" ? geometry.arcs : geometry.arcs.flat()
    for (const index of rings.flat()) {
      if (!first.has(unsigned(index))) first.set(unsigned(index), index)
    }
  }
  return [...first].sort(([a], [b]) => a - b).map(([, index]) => index)
}

function ends(topology: Topology, index: number): [string, string] {
  let x = 0
  let y = 0
  const arc = arcAt(topology, index)
  for (const [stepX = 0, stepY = 0] of arc) {
    x += stepX
    y += stepY
  }
  const head = String(arc[0])
  const tail = String([x, y])
  return index < 0 ? [tail, head] : [head, tail]
}

type Fragment = { arcs: number[]; start: string; end: string }

function emptyArcsFirst(
  topology: Topology,
  indexes: readonly number[]
): number[] {
  const ordered = [...indexes]
  let next = 0
  ordered.forEach((index, at) => {
    const arc = arcAt(topology, index)
    const [x, y] = arc[1] ?? []
    if (arc.length >= 3 || x !== 0 || y !== 0) return
    const displaced = ordered[next]
    if (displaced === undefined) return
    ordered[next] = index
    ordered[at] = displaced
    next += 1
  })
  return ordered
}

function stitch(topology: Topology, indexes: readonly number[]): number[][] {
  const byStart = new Map<string, Fragment>()
  const byEnd = new Map<string, Fragment>()
  const keep = (fragment: Fragment) => {
    byStart.set(fragment.start, fragment)
    byEnd.set(fragment.end, fragment)
  }
  const ordered = emptyArcsFirst(topology, indexes)
  for (const index of ordered) {
    const [start, end] = ends(topology, index)
    const before = byEnd.get(start)
    const after = byStart.get(end)
    if (before !== undefined) {
      byEnd.delete(before.end)
      before.arcs.push(index)
      before.end = end
      if (after !== undefined) byStart.delete(after.start)
      if (after === undefined || after === before) {
        keep(before)
      } else {
        keep({
          arcs: before.arcs.concat(after.arcs),
          start: before.start,
          end: after.end,
        })
      }
    } else if (after !== undefined) {
      byStart.delete(after.start)
      after.arcs.unshift(index)
      after.start = start
      const joined = byEnd.get(start)
      if (joined !== undefined) byEnd.delete(joined.end)
      if (joined === undefined || joined === after) {
        keep(after)
      } else {
        keep({
          arcs: joined.arcs.concat(after.arcs),
          start: joined.start,
          end: after.end,
        })
      }
    } else {
      keep({ arcs: [index], start, end })
    }
  }
  const fragments: number[][] = []
  for (const fragment of byEnd.values()) {
    byStart.delete(fragment.start)
    fragments.push(fragment.arcs)
  }
  for (const fragment of byStart.values()) fragments.push(fragment.arcs)
  const stitched = new Set(fragments.flat().map(unsigned))
  for (const index of ordered) {
    if (!stitched.has(unsigned(index))) fragments.push([index])
  }
  return fragments
}

export function mesh(topology: Topology, name: string) {
  const arcs = eachArcOnce(geometries(topology, name))
  return {
    type: "MultiLineString",
    coordinates: stitch(topology, arcs).map((part) => line(topology, part)),
  }
}
