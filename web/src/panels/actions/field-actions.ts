import {
  rowValue,
  type FieldConfig,
  type LinkScope,
  type ResolvedLink,
} from "../field-config"
import {
  actionRequest,
  parseActions,
  type ActionContext,
  type ActionValue,
  type PendingRequest,
  type RunnableAction,
} from "./actions"
import { wireText } from "../display-read"

export type FieldAction = RunnableAction & { override: number | null }

export type OneClickTarget =
  { kind: "link"; link: ResolvedLink } | { kind: "action"; action: FieldAction }

export function fieldActions(
  config: Pick<FieldConfig, "actions" | "actionsOverride">,
  scope: LinkScope
): FieldAction[] {
  return parseActions(config.actions, (name) => rowValue(scope, name)).map(
    (action) => ({ ...action, override: config.actionsOverride })
  )
}

function fieldActionValue(
  scope: Pick<LinkScope, "value" | "valueText">
): ActionValue | null {
  const { value, valueText } = scope
  if (value === undefined && valueText === undefined) return null
  const raw = value === undefined || value === null ? "" : wireText(value)
  return {
    raw,
    text: valueText ?? raw,
    numeric: typeof value === "number" && Number.isFinite(value) ? value : null,
  }
}

export function fieldActionRequest({
  context,
  panelId,
  action,
  scope,
  fromMs,
  toMs,
}: {
  context: ActionContext
  panelId: string
  action: FieldAction
  scope: LinkScope
  fromMs: number
  toMs: number
}): PendingRequest {
  return actionRequest({
    context,
    panelId,
    target: { override: action.override },
    value: fieldActionValue(scope),
    action,
    vars: scope.vars,
    fromMs,
    toMs,
  })
}

export function oneClickTarget(
  links: ResolvedLink[],
  actions: FieldAction[]
): OneClickTarget | null {
  if (links.length + actions.length !== 1) return null
  const [link] = links
  if (link) return link.oneClick ? { kind: "link", link } : null
  const [action] = actions
  return action?.oneClick ? { kind: "action", action } : null
}
