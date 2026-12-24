import type { StatusTone } from "@/components/status-label"
import type { components } from "@/api/schema.gen"

import type { ImportSourceDatasource } from "./errors"

export type ImportReport = components["schemas"]["ImportReport"]
type Status = components["schemas"]["ImportPanelLine"]["status"]

export type ReportFilter = "attention" | "partial" | "placeholder" | "all"

export type ReportLine = {
  key: string
  kind: "panel" | "note"
  title: string
  subtitle: string | null
  status: Status
  reasons: string[]
  paths: string
}

export const reportFilters: { id: ReportFilter; label: string }[] = [
  { id: "all", label: "All" },
  { id: "attention", label: "Needs a look" },
  { id: "partial", label: "Partial" },
  { id: "placeholder", label: "Placeholders" },
]

export function filterCounts(
  report: ImportReport
): Record<ReportFilter, number> {
  return {
    attention: filterLines(report, "attention").length,
    partial: filterLines(report, "partial").length,
    placeholder: filterLines(report, "placeholder").length,
    all: filterLines(report, "all").length,
  }
}

export function initialFilter(report: ImportReport): ReportFilter {
  return filterCounts(report).attention > 0 ? "attention" : "all"
}

export function statusLabel(status: Status): {
  tone: StatusTone
  text: string
} {
  switch (status) {
    case "imported":
      return { tone: "ok", text: "Imported" }
    case "partial":
      return { tone: "warning", text: "Partial" }
    case "placeholder":
      return { tone: "warning", text: "Placeholder" }
    case "unverified":
      return { tone: "critical", text: "Unverified" }
  }
}

function showsStatus(filter: ReportFilter, status: Status): boolean {
  switch (filter) {
    case "attention":
      return status !== "imported"
    case "partial":
      return status === "partial"
    case "placeholder":
      return status === "placeholder"
    case "all":
      return true
  }
}

function panelLines(report: ImportReport, filter: ReportFilter): ReportLine[] {
  return report.panels
    .filter((panel) => showsStatus(filter, panel.status))
    .map((panel) => {
      const type =
        panel.status === "placeholder" ? panel.source_type : panel.type
      return {
        key: `panel:${panel.panel_id}`,
        kind: "panel",
        title: panel.title,
        subtitle: panel.row === null ? type : `${type} · ${panel.row}`,
        status: panel.status,
        reasons: panel.reasons,
        paths: panel.paths.join(", "),
      }
    })
}

function noteLines(report: ImportReport, filter: ReportFilter): ReportLine[] {
  return report.notes
    .map((note, index) => ({ note, index }))
    .filter(({ note }) => showsStatus(filter, note.status))
    .map(({ note, index }) => ({
      key: `note:${index}`,
      kind: "note",
      title: note.subject,
      subtitle: null,
      status: note.status,
      reasons: [note.reason],
      paths: note.paths.join(", "),
    }))
}

export function filterLines(
  report: ImportReport,
  filter: ReportFilter
): ReportLine[] {
  return [...panelLines(report, filter), ...noteLines(report, filter)]
}

export function visibleDatasources(
  datasources: ImportSourceDatasource[]
): ImportSourceDatasource[] {
  return datasources.filter(
    (datasource) => datasource.kind !== null || datasource.panels > 0
  )
}

const kindLabels: Record<string, string> = {
  clickhouse: "ClickHouse",
  loki: "Loki",
  prometheus: "Prometheus",
  tempo: "Tempo",
}

export function datasourceKindLabel(kind: string): string {
  return kindLabels[kind] ?? kind
}

export function blockingReason(
  datasources: ImportSourceDatasource[]
): string | null {
  const blocking = visibleDatasources(datasources).find(
    (datasource) =>
      datasource.kind !== null &&
      datasource.match === null &&
      datasource.candidates.length > 0
  )
  return blocking ? `Choose a datasource for ${blocking.key}.` : null
}
