import type { ReactNode } from "react"

import type { Block, Observation } from "./queries"
import { describeInstant } from "@/lib/time"

export type RunFinding = NonNullable<Observation["findings"]>[number]

const kindLabels: Record<
  NonNullable<RunFinding["root_cause"]>["kind"],
  string
> = {
  deploy: "Deploy",
  config_or_flag: "Config or flag",
  dependency: "Dependency",
  resource: "Resource",
  data: "Data",
  traffic: "Traffic",
  infrastructure: "Infrastructure",
  unknown: "Unknown",
}

type Cause = RunFinding["causes"][number]

export function hasFindingHeader(finding: RunFinding): boolean {
  return (
    finding.root_cause !== null ||
    finding.causes.length > 0 ||
    finding.onset !== null ||
    finding.impact !== null ||
    finding.confidence !== null ||
    finding.ruled_out.length > 0 ||
    finding.next_steps.length > 0 ||
    finding.no_incident
  )
}

function hasUnverified(finding: RunFinding): boolean {
  return finding.unverified.length > 0
}

type UnverifiedItem = RunFinding["unverified"][number]
type UnreadKind = Exclude<UnverifiedItem["kind"], "candidate">

function subjectOf(kind: UnreadKind, count: number): string {
  switch (kind) {
    case "figure":
      return count === 1 ? "1 figure" : `${count} figures`
    case "component":
      return count === 1 ? "1 cause component" : `${count} cause components`
    case "trigger":
      return count === 1 ? "1 trigger key" : `${count} trigger keys`
    case "onset":
      return "the onset time"
    case "fact":
      return count === 1 ? "1 cited fact" : `${count} cited facts`
    case "trace_id":
      return count === 1 ? "1 trace id" : `${count} trace ids`
  }
}

export function unverifiedLine(finding: RunFinding): string {
  const unread: { kind: UnreadKind; text: string }[] = []
  const open: string[] = []
  for (const item of finding.unverified) {
    if (item.kind === "candidate") open.push(item.text)
    else unread.push({ kind: item.kind, text: item.text })
  }
  const candidates =
    open.length === 0
      ? ""
      : `${open.length === 1 ? "1 triage candidate was" : `${open.length} triage candidates were`} left open when the investigation ended: ${open.join(", ")}`
  return [unreadLine(unread), candidates].filter((s) => s !== "").join(". ")
}

function unreadLine(
  items: readonly { kind: UnreadKind; text: string }[]
): string {
  if (items.length === 0) return ""
  const counts = new Map<UnreadKind, number>()
  for (const item of items) {
    counts.set(item.kind, (counts.get(item.kind) ?? 0) + 1)
  }
  const subjects = [...counts].map(([kind, n]) => subjectOf(kind, n))
  const subject =
    subjects.length > 1
      ? `${subjects.slice(0, -1).join(", ")} and ${subjects.at(-1)}`
      : (subjects[0] ?? "")
  const plural =
    subjects.length > 1 ||
    (counts.get("figure") ?? 0) > 1 ||
    (counts.get("component") ?? 0) > 1 ||
    (counts.get("trigger") ?? 0) > 1 ||
    (counts.get("fact") ?? 0) > 1 ||
    (counts.get("trace_id") ?? 0) > 1
  const texts = items.map((item) => item.text).join(", ")
  const sentence = `${subject} ${plural ? "were" : "was"} not found in what the agent read: ${texts}`
  return sentence.charAt(0).toUpperCase() + sentence.slice(1)
}

export function headerBlocks(
  blocks: readonly Block[],
  findings: Observation["findings"]
): Map<string, RunFinding> {
  const headers = new Map<string, RunFinding>()
  for (const finding of findings ?? []) {
    if (!hasFindingHeader(finding) && !hasUnverified(finding)) continue
    const answers = blocks
      .filter((b) => b.kind === "text" && b.run_id === finding.run_id)
      .toSorted((a, b) => a.position - b.position)
    const answer = answers.find((b) => b.state === "live") ?? answers[0]
    if (answer !== undefined) headers.set(answer.id, finding)
  }
  return headers
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex gap-2">
      <dt className="w-20 flex-none text-muted-foreground">{label}</dt>
      <dd className="min-w-0 flex-1 break-words">{children}</dd>
    </div>
  )
}

function ItemsRow({
  label,
  items,
}: {
  label: string
  items: readonly string[]
}) {
  return (
    <Row label={label}>
      <ul className="list-disc pl-4">
        {items.map((item, index) => (
          <li key={index}>{item}</li>
        ))}
      </ul>
    </Row>
  )
}

function listsCauses(finding: RunFinding): boolean {
  return (
    finding.causes.length > 1 ||
    finding.causes.some((cause) => cause.band !== null || !cause.stated)
  )
}

function componentText(component: Cause["component"]): string {
  return component.namespace === null
    ? component.name
    : `${component.namespace}/${component.name}`
}

function CauseItem({ cause, all }: { cause: Cause; all: readonly Cause[] }) {
  const source = cause.knock_on_of === null ? undefined : all[cause.knock_on_of]
  return (
    <li>
      <span className="font-medium">{componentText(cause.component)}</span>
      <span className="text-muted-foreground">
        {" "}
        · {kindLabels[cause.kind]}
        {cause.band === null ? null : ` · ${cause.band}`}
        {source === undefined
          ? null
          : ` · knock-on of ${componentText(source.component)}`}
      </span>
      {" - "}
      {cause.mechanism}
      {cause.trigger === null ? null : (
        <span className="text-muted-foreground">
          {" "}
          ({cause.trigger.key}
          {cause.trigger.value === null ? "" : ` = ${cause.trigger.value}`})
        </span>
      )}
    </li>
  )
}

function CauseList({ causes }: { causes: readonly Cause[] }) {
  const stated = causes.filter((cause) => cause.stated)
  const unconfirmed = causes.filter((cause) => !cause.stated)
  return (
    <>
      {stated.length === 0 ? null : (
        <ol aria-label="Causes" className="list-decimal pl-4">
          {stated.map((cause, index) => (
            <CauseItem key={index} cause={cause} all={causes} />
          ))}
        </ol>
      )}
      {unconfirmed.length === 0 ? null : (
        <dl>
          <Row label="Unconfirmed">
            <ul aria-label="Unconfirmed causes" className="list-disc pl-4">
              {unconfirmed.map((cause, index) => (
                <CauseItem key={index} cause={cause} all={causes} />
              ))}
            </ul>
          </Row>
        </dl>
      )}
    </>
  )
}

function UnverifiedLine({ finding }: { finding: RunFinding }) {
  const line = unverifiedLine(finding)
  return <p className="text-xs text-muted-foreground">{line}</p>
}

export function FindingHeader({ finding }: { finding: RunFinding }) {
  return (
    <div className="mb-3 flex flex-col gap-1">
      {hasFindingHeader(finding) ? <FindingSummary finding={finding} /> : null}
      {hasUnverified(finding) ? <UnverifiedLine finding={finding} /> : null}
    </div>
  )
}

function FindingSummary({ finding }: { finding: RunFinding }) {
  const cause = finding.root_cause
  return (
    <section
      aria-label="Answer summary"
      className="flex flex-col gap-1 rounded-card border border-border px-3 py-2 text-13"
    >
      {finding.no_incident ? (
        <p className="font-medium">No incident found</p>
      ) : null}
      {listsCauses(finding) ? (
        <CauseList causes={finding.causes} />
      ) : cause === null ? null : (
        <p>
          <span className="font-medium">{cause.component}</span>
          <span className="text-muted-foreground">
            {" "}
            · {kindLabels[cause.kind]}
          </span>
          {" - "}
          {cause.summary}
        </p>
      )}
      <dl className="flex flex-col gap-0.5">
        {finding.onset === null ? null : (
          <Row label="Started">{describeInstant(finding.onset)}</Row>
        )}
        {finding.impact === null ? null : (
          <Row label="Impact">{finding.impact}</Row>
        )}
        {finding.confidence === null ? null : (
          <Row label="Confidence">{finding.confidence}</Row>
        )}
        {finding.ruled_out.length === 0 ? null : (
          <ItemsRow label="Ruled out" items={finding.ruled_out} />
        )}
        {finding.next_steps.length === 0 ? null : (
          <ItemsRow label="Next steps" items={finding.next_steps} />
        )}
      </dl>
    </section>
  )
}
