import type { components } from "@/api/schema.gen"

type Finding = components["schemas"]["Finding"]
type NotChecked = components["schemas"]["FindingNotChecked"]
type CheckedDatasource = components["schemas"]["FindingCheckedDatasource"]

export type EvidenceItem = {
  id: string
  label: string
  title: string
  from: string
  to: string
  own: boolean
}

function evidenceNumber(id: string): number | null {
  const match = /^evidence-([0-9]+)$/.exec(id)
  return match === null ? null : Number(match[1])
}

export function evidenceItems(
  finding: Pick<Finding, "evidence" | "evidence_windows" | "from" | "to">
): EvidenceItem[] {
  return finding.evidence.map((panel, index) => {
    const id = typeof panel.id === "string" ? panel.id : `evidence-${index + 1}`
    const title = typeof panel.title === "string" ? panel.title : ""
    const window = finding.evidence_windows?.find(
      (item) => item.panel_id === id
    )
    return {
      id,
      label: `E${evidenceNumber(id) ?? index + 1}`,
      title: title === "" ? `Evidence ${index + 1}` : title,
      from: window?.from ?? finding.from,
      to: window?.to ?? finding.to,
      own: window?.own ?? false,
    }
  })
}

export function datasourceNames(
  finding: {
    checked_datasources?: readonly CheckedDatasource[] | undefined
    not_checked?: readonly NotChecked[] | undefined
  },
  fallback: ReadonlyMap<string, string> = new Map()
): ReadonlyMap<string, string> {
  const names = new Map(fallback)
  for (const item of finding.checked_datasources ?? []) {
    if (item.name !== null) names.set(item.uid, item.name)
  }
  for (const item of finding.not_checked ?? []) {
    if (item.datasource !== null && typeof item.datasource_name === "string")
      names.set(item.datasource, item.datasource_name)
  }
  return names
}

function plainLine(line: string): string {
  return line
    .replace(/^[#>\-*+\s]+/, "")
    .replace(/\*\*|__/g, "")
    .trim()
}

function sameText(a: string, b: string): boolean {
  const flat = (text: string) => text.replace(/\s+/g, " ").trim().toLowerCase()
  return flat(a) === flat(b)
}

export function firstLine(markdown: string): string {
  const lines = markdown.split("\n").map((line) => line.trim())
  return plainLine(lines.find((line) => line !== "") ?? "")
}

export function leadSentence(
  finding: Pick<Finding, "markdown" | "claims">
): string | null {
  const claims = finding.claims ?? []
  if (claims.length === 0) return null
  const line = firstLine(finding.markdown)
  if (line === "" || claims.some((claim) => sameText(claim.text, line)))
    return null
  return line
}

export function panelDatasource(panel: unknown): string | null {
  if (typeof panel !== "object" || panel === null) return null
  if ("datasource" in panel && typeof panel.datasource === "string")
    return panel.datasource
  if (!("queries" in panel) || !Array.isArray(panel.queries)) return null
  const queries: unknown[] = panel.queries
  for (const query of queries) {
    if (
      typeof query === "object" &&
      query !== null &&
      "datasource" in query &&
      typeof query.datasource === "string"
    )
      return query.datasource
  }
  return null
}
