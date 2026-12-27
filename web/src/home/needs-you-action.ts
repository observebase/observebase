import {
  inGeneral,
  itemLink,
  type InboxItem,
  type ItemLink,
} from "@/inbox/inbox-item"

export type NeedsYouAction =
  | {
      kind: "link"
      label: "Review" | "Reply" | "Open" | "Share" | "Change role"
      to: ItemLink
    }
  | { kind: "retry"; requestId: string }
  | { kind: "decide-access"; requestId: string; name: string }

function linkAction(
  item: InboxItem,
  label: "Review" | "Reply" | "Open" | "Share" | "Change role"
): NeedsYouAction | null {
  const to = itemLink(item)
  return to === null ? null : { kind: "link", label, to }
}

export function needsYouAction(item: InboxItem): NeedsYouAction | null {
  switch (item.reason) {
    case "proposal":
    case "requested_block":
    case "suggested_change":
      return linkAction(item, "Review")
    case "mention":
    case "reply":
    case "question":
      return linkAction(item, "Reply")
    case "repaired":
    case "proposal_closed":
    case "custom_agent_wake":
    case "custom_agent_finding":
      return linkAction(item, "Open")
    case "access_request":
      return linkAction(item, inGeneral(item) ? "Change role" : "Share")
    case "datasource_access":
      return {
        kind: "decide-access",
        requestId: item.target.id,
        name: item.target_title ?? "this datasource",
      }
    case "run_failed":
      return item.target.kind === "run"
        ? { kind: "retry", requestId: item.target.id }
        : null
    case null:
      return null
  }
}
