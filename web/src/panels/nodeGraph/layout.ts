export type Point = { x: number; y: number }
export type Layout = Map<string, Point>
export type LayoutNode = { id: string; title: string }
export type LayoutEdge = { source: string; target: string }

export type LayeredLayout = { points: Layout; lanes: Map<string, Point[]> }

type Adjacency = number[][]

const laneSize = 1 / 4

export function edgeKey({ source, target }: LayoutEdge): string {
  return `${source}\n${target}`
}

function entry<T>(items: ArrayLike<T>, index: number): T {
  const item = items[index]
  if (item === undefined) throw new RangeError(`No graph entry at ${index}`)
  return item
}

function successorsOf(
  nodes: readonly LayoutNode[],
  edges: readonly LayoutEdge[]
): Adjacency {
  const index = new Map(nodes.map((node, at) => [node.id, at]))
  const out: Adjacency = nodes.map(() => [])
  for (const edge of edges) {
    const from = index.get(edge.source)
    const to = index.get(edge.target)
    if (from !== undefined && to !== undefined && from !== to) {
      entry(out, from).push(to)
    }
  }
  return out
}

function withoutCycles(out: Adjacency): Adjacency {
  const active = 1
  const done = 2
  const state = new Uint8Array(out.length)
  const acyclic = out.map(() => new Set<number>())
  for (let root = 0; root < out.length; root++) {
    if (state[root] !== 0) continue
    state[root] = active
    const stack: [node: number, next: number][] = [[root, 0]]
    for (let top = stack.at(-1); top !== undefined; top = stack.at(-1)) {
      const [node, next] = top
      const targets = entry(out, node)
      if (next === targets.length) {
        state[node] = done
        stack.pop()
        continue
      }
      top[1]++
      const to = entry(targets, next)
      if (state[to] === active) {
        entry(acyclic, to).add(node)
        continue
      }
      entry(acyclic, node).add(to)
      if (state[to] === 0) {
        state[to] = active
        stack.push([to, 0])
      }
    }
  }
  return acyclic.map((targets) => [...targets])
}

function longestPathLayers(out: Adjacency): number[] {
  const waiting = new Array<number>(out.length).fill(0)
  for (const targets of out) {
    for (const to of targets) waiting[to] = entry(waiting, to) + 1
  }
  const layers = new Array<number>(out.length).fill(0)
  const queue = waiting.flatMap((count, at) => (count === 0 ? [at] : []))
  for (let head = 0; head < queue.length; head++) {
    const from = entry(queue, head)
    for (const to of entry(out, from)) {
      layers[to] = Math.max(entry(layers, to), entry(layers, from) + 1)
      const left = entry(waiting, to) - 1
      waiting[to] = left
      if (left === 0) queue.push(to)
    }
  }
  return layers
}

function reversed(out: Adjacency): Adjacency {
  const back: Adjacency = out.map(() => [])
  out.forEach((targets, from) => {
    for (const to of targets) entry(back, to).push(from)
  })
  return back
}

function orderWithinLayers(
  layers: readonly number[],
  out: Adjacency,
  sizeOf: (node: number) => number
): Float64Array {
  const rows: number[][] = []
  layers.forEach((layer, node) => {
    while (rows.length <= layer) rows.push([])
    entry(rows, layer).push(node)
  })
  const height = new Float64Array(layers.length)
  const center = (row: number[]) => {
    let top = -row.reduce((sum, node) => sum + sizeOf(node), 0) / 2
    for (const node of row) {
      height[node] = top + sizeOf(node) / 2
      top += sizeOf(node)
    }
  }
  rows.forEach(center)

  const reorder = (row: number[], neighbours: Adjacency) => {
    const keys = new Map(
      row.map((node) => {
        const near = entry(neighbours, node)
        const key =
          near.length === 0
            ? entry(height, node)
            : near.reduce((sum, other) => sum + entry(height, other), 0) /
              near.length
        return [node, key]
      })
    )
    row.sort((a, b) => (keys.get(a) ?? 0) - (keys.get(b) ?? 0))
    center(row)
  }

  const incoming = reversed(out)
  for (let layer = 1; layer < rows.length; layer++)
    reorder(entry(rows, layer), incoming)
  for (let layer = rows.length - 2; layer >= 0; layer--) {
    reorder(entry(rows, layer), out)
  }
  return height
}

export function layeredLayout(
  nodes: readonly LayoutNode[],
  edges: readonly LayoutEdge[]
): LayeredLayout {
  const acyclic = withoutCycles(successorsOf(nodes, edges))
  const layers = longestPathLayers(acyclic)
  const index = new Map(nodes.map((node, at) => [node.id, at]))
  const out: Adjacency = nodes.map(() => [])
  const laneAt = new Map<string, number>()
  const lanesOf = new Map<string, number[]>()

  for (const edge of edges) {
    const source = index.get(edge.source)
    const target = index.get(edge.target)
    if (source === undefined || target === undefined || source === target) {
      continue
    }
    const forward = entry(layers, source) < entry(layers, target)
    const [left, right] = forward ? [source, target] : [target, source]
    const lanes: number[] = []
    let previous = left
    for (
      let layer = entry(layers, left) + 1;
      layer < entry(layers, right);
      layer++
    ) {
      const key = `${String(right)}:${String(forward)}:${String(layer)}`
      let lane = laneAt.get(key)
      if (lane === undefined) {
        lane = layers.push(layer) - 1
        out.push([])
        laneAt.set(key, lane)
      }
      entry(out, previous).push(lane)
      lanes.push(lane)
      previous = lane
    }
    entry(out, previous).push(right)
    lanesOf.set(edgeKey(edge), forward ? lanes : lanes.reverse())
  }

  const heights = orderWithinLayers(layers, out, (node) =>
    node < nodes.length ? 1 : laneSize
  )
  const pointOf = (at: number): Point => ({
    x: entry(layers, at),
    y: entry(heights, at),
  })
  return {
    points: new Map(nodes.map((node, at) => [node.id, pointOf(at)])),
    lanes: new Map(
      [...lanesOf].map(([key, lanes]) => [key, lanes.map(pointOf)])
    ),
  }
}

function compareText(a: string, b: string): number {
  if (a === b) return 0
  return a < b ? -1 : 1
}

export function gridLayout(nodes: readonly LayoutNode[]): Layout {
  const columns = Math.ceil(Math.sqrt(nodes.length))
  const sorted = [...nodes].sort(
    (a, b) => compareText(a.title, b.title) || compareText(a.id, b.id)
  )
  return new Map(
    sorted.map((node, at) => [
      node.id,
      { x: at % columns, y: Math.floor(at / columns) },
    ])
  )
}
