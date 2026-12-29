type Field = { values: readonly number[]; any: boolean }
type Cron = {
  minute: Field
  hour: Field
  dayOfMonth: Field
  month: Field
  dayOfWeek: Field
}

const shorthands: Readonly<Record<string, string>> = {
  "@hourly": "0 * * * *",
  "@daily": "0 0 * * *",
  "@weekly": "0 0 * * 0",
  "@monthly": "0 0 1 * *",
}

const monthNames = "jan feb mar apr may jun jul aug sep oct nov dec".split(" ")
const dayNames = "sun mon tue wed thu fri sat".split(" ")
const weekdays = [
  "Monday",
  "Tuesday",
  "Wednesday",
  "Thursday",
  "Friday",
  "Saturday",
  "Sunday",
]

const maxCronLength = 200
const mostTimesNamed = 4
const mostDaysNamed = 4
const partPattern = /^(?:([*?])|(\w+)(?:-(\w+))?)(?:\/(\d+))?$/

export function normalCron(text: string): string {
  return text.trim().split(/\s+/).join(" ")
}

function numberOf(text: string, names: readonly string[], first: number) {
  if (/^\d+$/.test(text)) return Number(text)
  const at = names.indexOf(text.toLowerCase())
  return at === -1 ? Number.NaN : at + first
}

function readField(
  text: string,
  first: number,
  last: number,
  names: readonly string[] = []
): Field | null {
  const values = new Set<number>()
  let any = false
  for (const part of text.split(",")) {
    const match = partPattern.exec(part)
    if (match === null) return null
    const [, star, low, high, stepText] = match
    const step = stepText === undefined ? 1 : Number(stepText)
    const from = low === undefined ? first : numberOf(low, names, first)
    const single = high === undefined && stepText === undefined
    const to =
      star !== undefined || (high === undefined && !single)
        ? last
        : numberOf(high ?? low ?? "", names, first)
    if (!(from >= first && to <= last && from <= to && step > 0)) return null
    if (star !== undefined && step === 1) any = true
    for (let value = from; value <= to; value += step) values.add(value)
  }
  return { values: [...values].sort((a, b) => a - b), any }
}

function sundayAsZero(daysOfWeek: string): string {
  return daysOfWeek
    .split(",")
    .map((day) => (day === "7" ? "0" : day.replace(/-7$/, "-6,0")))
    .join(",")
}

function readCron(text: string): Cron | null {
  const expression = normalCron(text)
  if (expression.length > maxCronLength) return null
  const fields = (shorthands[expression] ?? expression).split(" ")
  if (fields.length !== 5) return null
  const [m = "", h = "", dom = "", mon = "", dow = ""] = fields
  const minute = readField(m, 0, 59)
  const hour = readField(h, 0, 23)
  const dayOfMonth = readField(dom, 1, 31)
  const month = readField(mon, 1, 12, monthNames)
  const dayOfWeek = readField(sundayAsZero(dow), 0, 6, dayNames)
  return minute && hour && dayOfMonth && month && dayOfWeek
    ? { minute, hour, dayOfMonth, month, dayOfWeek }
    : null
}

export function cronProblem(text: string): string | null {
  const expression = normalCron(text)
  if (expression === "") return "Give a cron expression, such as 0 9 * * *."
  if (expression.includes("=")) {
    return "Pick the time zone below, not inside the expression."
  }
  if (expression.startsWith("@") && !(expression in shorthands)) {
    return "Use @hourly, @daily, @weekly or @monthly, or five fields."
  }
  if (!expression.startsWith("@") && expression.split(" ").length !== 5) {
    return "Use five fields: minute, hour, day of month, month and day of week."
  }
  return readCron(expression) === null
    ? "This is not a valid cron expression."
    : null
}

function stepOf(values: readonly number[], size: number): number {
  const step = size / values.length
  return Number.isInteger(step) && values.every((v, i) => v === i * step)
    ? step
    : 0
}

function listed(items: readonly (string | number)[]): string {
  return items.length < 2
    ? items.join("")
    : `${items.slice(0, -1).join(", ")} and ${items.at(-1)}`
}

function hourlyWords(minutes: readonly number[]): string | null {
  const step = stepOf(minutes, 60)
  if (step === 1) return "Every minute"
  if (step > 1 && minutes.length > 1) return `Every ${step} minutes`
  const [minute] = minutes
  if (minute === undefined || minutes.length > 1) return null
  if (minute === 0) return "Every hour"
  return `Every hour at ${minute} minute${minute === 1 ? "" : "s"} past`
}

function dayWords({ dayOfMonth, dayOfWeek }: Cron): string | null {
  if (dayOfMonth.any && dayOfWeek.any) return "Every day"
  if (dayOfMonth.any) {
    if (dayOfWeek.values.join() === "1,2,3,4,5") return "Every weekday"
    const names = weekdays.filter((_, i) =>
      dayOfWeek.values.includes((i + 1) % 7)
    )
    return names.length > mostDaysNamed ? null : `Every ${listed(names)}`
  }
  const days = dayOfMonth.values
  if (!dayOfWeek.any || days.length > mostDaysNamed) return null
  return `On day${days.length === 1 ? "" : "s"} ${listed(days)} of every month`
}

function plainWords(cron: Cron): string | null {
  const { minute, hour, month, dayOfMonth, dayOfWeek } = cron
  if (month.values.length !== 12) return null
  const anyDay = dayOfMonth.any && dayOfWeek.any
  if (anyDay && hour.values.length === 24) return hourlyWords(minute.values)
  const [at] = minute.values
  if (at === undefined || minute.values.length > 1) return null
  const step = stepOf(hour.values, 24)
  if (anyDay && at === 0 && step > 0 && hour.values.length > 2) {
    return `Every ${step} hours`
  }
  const days = dayWords(cron)
  if (days === null || hour.values.length > mostTimesNamed) return null
  const two = (value: number) => String(value).padStart(2, "0")
  return `${days} at ${listed(hour.values.map((h) => `${two(h)}:${two(at)}`))}`
}

export function cronWords(expression: string, timeZone: string): string {
  const cron = readCron(expression)
  const words = cron === null ? null : plainWords(cron)
  return `${words ?? normalCron(expression)} (${timeZone})`
}
