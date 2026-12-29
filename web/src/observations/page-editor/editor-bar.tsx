import {
  Code2Icon,
  Heading1Icon,
  Heading2Icon,
  Heading3Icon,
  ListChecksIcon,
  ListIcon,
  ListOrderedIcon,
  MinusIcon,
  QuoteIcon,
  TableIcon,
} from "lucide-react"
import { toast } from "sonner"

import { addProblemText } from "../block-rows"
import { PageBar, type BarItem, type PanelSources } from "../page-bar"
import { useAddBlock } from "../queries"
import { insertPiece, makeRoom, type PieceKind } from "./insert-piece"
import { usePageScreen } from "./page-screen"

type Piece = { kind: PieceKind; label: string; icon: BarItem["icon"] }

const lists: readonly Piece[] = [
  {
    kind: "bullets",
    label: "Bulleted list",
    icon: <ListIcon aria-hidden="true" />,
  },
  {
    kind: "numbers",
    label: "Numbered list",
    icon: <ListOrderedIcon aria-hidden="true" />,
  },
  {
    kind: "checklist",
    label: "Checklist",
    icon: <ListChecksIcon aria-hidden="true" />,
  },
]

const pieces: readonly Piece[] = [
  {
    kind: "heading1",
    label: "Heading 1",
    icon: <Heading1Icon aria-hidden="true" />,
  },
  {
    kind: "heading2",
    label: "Heading 2",
    icon: <Heading2Icon aria-hidden="true" />,
  },
  {
    kind: "heading3",
    label: "Heading 3",
    icon: <Heading3Icon aria-hidden="true" />,
  },
  { kind: "table", label: "Table", icon: <TableIcon aria-hidden="true" /> },
  { kind: "quote", label: "Quote", icon: <QuoteIcon aria-hidden="true" /> },
  { kind: "code", label: "Code block", icon: <Code2Icon aria-hidden="true" /> },
  { kind: "divider", label: "Divider", icon: <MinusIcon aria-hidden="true" /> },
]

export function EditorBar({
  panels,
  onAsk,
}: {
  panels: PanelSources
  onAsk: () => void
}) {
  const { observation, page, arrange, canComment, onAdded } = usePageScreen()
  const freeze = useAddBlock(observation.id, () => makeRoom(page))
  const { editor } = page.session

  function itemFor({ kind, label, icon }: Piece): BarItem {
    return {
      label,
      icon,
      onSelect: () => {
        const tr = insertPiece(editor.state, kind, page.hasCursor)
        if (tr !== null) editor.view.dispatch(tr)
        requestAnimationFrame(() => editor.view.focus())
      },
    }
  }

  return (
    <PageBar
      observationId={observation.id}
      blocks={observation.blocks ?? []}
      panels={panels}
      freezing={freeze.isPending}
      onFreeze={(block) =>
        freeze.mutate(
          { kind: "snapshot", from_block_id: block.id },
          {
            onSuccess: (added) => onAdded(added.block.id),
            onError: (error) => toast.error(addProblemText(error)),
          }
        )
      }
      lists={lists.map(itemFor)}
      pieces={pieces.map(itemFor)}
      onAsk={onAsk}
      canComment={canComment}
      arranging={arrange.arranging}
      place={() => makeRoom(page)}
    />
  )
}
