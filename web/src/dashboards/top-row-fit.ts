const titleSteps = ["whole", "no-views", "no-crumbs", "short-version"] as const

const fits = ["roomy", "snug", "tight"] as const

type Fit = (typeof fits)[number]

export const menuOrder = ["pin", "share", "proposals"] as const

export type Movable = (typeof menuOrder)[number]

export const menuNames: Record<Movable, string> = {
  pin: "pin",
  share: "share",
  proposals: "proposals",
}

export type FitWidths = Partial<Record<number, number>>

export type Step = {
  hideViews: boolean
  collapseCrumbs: boolean
  shortVersion: boolean
  fit: Fit
  moved: readonly Movable[]
}

const titleGivenWay = titleSteps.length - 1

const lastLabelStep = titleGivenWay + fits.length - 1

export function inMenuOrder(keys: readonly string[]): Movable[] {
  return menuOrder.filter((key) => keys.includes(key))
}

export function stepCount(movable: readonly Movable[]): number {
  return lastLabelStep + 1 + movable.length
}

export function stepAt(step: number, movable: readonly Movable[]): Step {
  const at = Math.max(step, 0)
  const title = Math.min(at, titleGivenWay)
  return {
    hideViews: title >= titleSteps.indexOf("no-views"),
    collapseCrumbs: title >= titleSteps.indexOf("no-crumbs"),
    shortVersion: title >= titleSteps.indexOf("short-version"),
    fit:
      fits[Math.min(Math.max(at - titleGivenWay, 0), fits.length - 1)] ??
      "tight",
    moved: movable.slice(0, Math.max(0, at - lastLabelStep)),
  }
}

export function nextStep(
  current: number,
  steps: number,
  available: number,
  needed: FitWidths
): number {
  const room = (step: number) => {
    const width = needed[step]
    return width !== undefined && width <= available + 0.5
  }
  for (let step = 0; step < current; step++) {
    if (room(step)) return step
  }
  if (needed[current] === undefined || room(current)) return current
  return Math.min(current + 1, steps - 1)
}

export function remeasured(
  needed: FitWidths,
  step: number,
  width: number
): FitWidths {
  const before = needed[step]
  const shift = before === undefined ? 0 : width - before
  const next: FitWidths = {}
  for (const [key, known] of Object.entries(needed)) {
    if (known !== undefined) next[Number(key)] = known + shift
  }
  next[step] = width
  return next
}

export const topRowGroup = "group/top-row"

export const labelWhenRoomy =
  "group-data-[fit=snug]/top-row:sr-only group-data-[fit=tight]/top-row:sr-only"

export const iconWhenTight = "hidden group-data-[fit=tight]/top-row:block"

export const wordWhenRoomy = "group-data-[fit=tight]/top-row:sr-only"

export const versionWhenRoomy = "group-data-[version=short]/top-row:hidden"

export const versionWhenTight =
  "hidden group-data-[version=short]/top-row:inline"
