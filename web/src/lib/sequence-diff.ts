export type DiffStep<T> = { kind: "same" | "add" | "del"; item: T }

const longestCompared = 400

function commonStart<T>(
  a: readonly T[],
  b: readonly T[],
  same: (x: T, y: T) => boolean
): number {
  const most = Math.min(a.length, b.length)
  for (let index = 0; index < most; index++) {
    const [x, y] = [a[index], b[index]]
    if (x === undefined || y === undefined || !same(x, y)) return index
  }
  return most
}

function compared<T>(
  a: readonly T[],
  b: readonly T[],
  same: (x: T, y: T) => boolean
): DiffStep<T>[] {
  if (a.length > longestCompared || b.length > longestCompared) {
    return [
      ...a.map((item): DiffStep<T> => ({ kind: "del", item })),
      ...b.map((item): DiffStep<T> => ({ kind: "add", item })),
    ]
  }

  const lcs = Array.from({ length: a.length + 1 }, () =>
    new Array<number>(b.length + 1).fill(0)
  )
  const cell = (i: number, j: number) => lcs[i]?.[j] ?? 0
  for (let i = a.length - 1; i >= 0; i--) {
    const row = lcs[i]
    const x = a[i]
    if (row === undefined || x === undefined) continue
    for (let j = b.length - 1; j >= 0; j--) {
      const y = b[j]
      row[j] =
        y !== undefined && same(x, y)
          ? cell(i + 1, j + 1) + 1
          : Math.max(cell(i + 1, j), cell(i, j + 1))
    }
  }

  const steps: DiffStep<T>[] = []
  let i = 0
  let j = 0
  for (;;) {
    const x = a[i]
    const y = b[j]
    if (x === undefined || y === undefined) break
    if (same(x, y)) {
      steps.push({ kind: "same", item: y })
      i++
      j++
    } else if (cell(i + 1, j) >= cell(i, j + 1)) {
      steps.push({ kind: "del", item: x })
      i++
    } else {
      steps.push({ kind: "add", item: y })
      j++
    }
  }
  for (const item of a.slice(i)) steps.push({ kind: "del", item })
  for (const item of b.slice(j)) steps.push({ kind: "add", item })
  return steps
}

export function sequenceDiff<T>(
  before: readonly T[],
  after: readonly T[],
  same: (x: T, y: T) => boolean = Object.is
): DiffStep<T>[] {
  const start = commonStart(before, after, same)
  const a = before.slice(start)
  const b = after.slice(start)
  const end = commonStart(a.toReversed(), b.toReversed(), same)
  const kept = (items: readonly T[]) =>
    items.map((item): DiffStep<T> => ({ kind: "same", item }))
  return [
    ...kept(after.slice(0, start)),
    ...compared(a.slice(0, a.length - end), b.slice(0, b.length - end), same),
    ...kept(b.slice(b.length - end)),
  ]
}
