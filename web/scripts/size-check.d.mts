export function firstLoadFiles(html: string): string[]

export function sizeProblems(input: {
  bytes: number
  budgetBytes: number
  firstLoad: string[]
  scripts: Record<string, string>
}): string[]
