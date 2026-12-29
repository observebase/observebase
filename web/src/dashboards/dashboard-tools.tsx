import type { ComponentProps } from "react"

import { ShareItem, ShareToggle } from "@/share/share-pane"

import { ActivityToggle } from "./activity-toggle"
import type { Tool } from "./dashboard-top-row"
import { duplicateBlockReason } from "./duplicate"
import { layoutPendingReason } from "./edit/details"
import { downloadSpec } from "./export-spec"
import type { useKioskMode } from "./kiosk/use-kiosk-mode"
import { MoreMenu } from "./more-menu"
import type { DashboardAccess } from "./permissions"
import {
  ProposalsButton,
  ProposalsItem,
  type useOpenProposals,
} from "./proposals-button"
import { timeTools } from "./time-tools"
import type { ShownSpec } from "./use-shown-spec"
import type { TimeRange } from "./use-time-range"
import type { ViewMode } from "./use-view-mode"

type MenuProps = Pick<
  ComponentProps<typeof MoreMenu>,
  | "annotations"
  | "onAddPanel"
  | "onEditDetails"
  | "onDuplicate"
  | "onDelete"
  | "cursorSync"
  | "onCursorSyncChange"
>

type Args = {
  dashboardId: string
  access: DashboardAccess
  shown: ShownSpec
  mode: ViewMode
  range: TimeRange
  openCount: number
  sharing: boolean
  onToggleCard: () => void
  onToggleShare: () => void
  openProposals: ReturnType<typeof useOpenProposals>
  enterKiosk: ReturnType<typeof useKioskMode>["enter"]
  menu: MenuProps
}

function moreTool({
  dashboardId,
  access,
  shown: { savedSpec, version, editing, pinned },
  mode,
  enterKiosk,
  menu,
}: Args): Tool {
  const unfinished = editing ? "finish the layout first" : null
  return {
    key: "more",
    row: (
      <MoreMenu
        {...menu}
        dashboardId={dashboardId}
        mayEdit={access.permissions.edit}
        mayDelete={access.can_delete}
        detailsBlockedBy={mode.detailsBlockedBy}
        duplicateBlockedBy={duplicateBlockReason({
          pinned,
          editingLayout: editing,
        })}
        deleteBlockedBy={unfinished}
        exportBlockedBy={unfinished}
        onEditJson={mode.dock.openSpec}
        onExport={() => downloadSpec(savedSpec, savedSpec.title, version)}
        onTvMode={() => enterKiosk()}
        onTvModeFolder={
          access.folder.personal ? null : () => enterKiosk("folder")
        }
      />
    ),
  }
}

export function dashboardTools(args: Args): Tool[] {
  const { dashboardId, access, shown, mode, range, openProposals } = args
  const { latest, spec, version, editing } = shown
  const share = {
    disabled: editing,
    disabledReason: layoutPendingReason,
    onToggle: args.onToggleShare,
  }
  const proposals: Tool[] =
    openProposals === null
      ? []
      : [
          {
            key: "proposals",
            row: <ProposalsButton open={openProposals} />,
            menu: <ProposalsItem open={openProposals} />,
          },
        ]
  return [
    {
      key: "activity",
      row: (
        <ActivityToggle
          pressed={mode.dock.cardView !== null}
          openCount={args.openCount}
          disabled={editing}
          disabledReason={layoutPendingReason}
          onToggle={args.onToggleCard}
        />
      ),
    },
    ...timeTools({
      dashboardId,
      spec,
      version,
      range,
      defaultRange:
        access.permissions.edit && mode.detailsBlockedBy === null
          ? latest
          : null,
    }),
    {
      key: "share",
      row: <ShareToggle {...share} pressed={args.sharing && !editing} />,
      menu: <ShareItem {...share} />,
    },
    ...proposals,
    moreTool(args),
  ]
}
