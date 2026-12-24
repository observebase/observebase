import { useQuery } from "@tanstack/react-query"
import { GitPullRequestArrowIcon } from "lucide-react"

import { iconWhenTight, wordWhenRoomy } from "./top-row-fit"
import { Link } from "@tanstack/react-router"

import { RelativeTime } from "@/components/relative-time"
import { Button } from "@/components/ui/button"
import {
  DropdownMenuLinkItem,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover"
import { proposalLink } from "@/lib/links"
import { dashboardProposalsQuery } from "@/proposals/queries"
import { actorText } from "@/lib/author"

type OpenProposals = NonNullable<ReturnType<typeof useOpenProposals>>

export function useOpenProposals(dashboardId: string) {
  const open = useQuery(dashboardProposalsQuery(dashboardId, "open")).data
  if (open === undefined || open.proposals.length === 0) return null
  const count = `${open.proposals.length}${open.next_cursor === null ? "" : "+"}`
  const word = open.proposals.length === 1 ? "proposal" : "proposals"
  return { proposals: open.proposals, count, word }
}

export function ProposalsButton({ open }: { open: OpenProposals }) {
  const { count, word } = open
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            variant="outline"
            size="sm"
            aria-haspopup="dialog"
            title={`${count} open ${word}`}
          />
        }
      >
        <GitPullRequestArrowIcon aria-hidden="true" className={iconWhenTight} />
        {count}
        <span className={wordWhenRoomy}>{` ${word}`}</span>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-80">
        <PopoverTitle>Proposals</PopoverTitle>
        <ul className="flex max-h-80 flex-col gap-2 overflow-auto">
          {open.proposals.map((proposal) => (
            <li key={proposal.id}>
              <Link
                {...proposalLink(proposal.id)}
                className="flex flex-col gap-0.5 rounded-control p-1.5 no-underline outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
              >
                <span className="text-13 font-medium wrap-anywhere">
                  {proposal.title}
                </span>
                <span className="flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">
                  <span>{actorText(proposal.actor)}</span>
                  <RelativeTime iso={proposal.created_at} />
                  {proposal.behind ? <span>Behind</span> : null}
                </span>
              </Link>
            </li>
          ))}
        </ul>
      </PopoverContent>
    </Popover>
  )
}

export function ProposalsItem({ open }: { open: OpenProposals }) {
  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger>
        <GitPullRequestArrowIcon aria-hidden="true" />
        {`${open.count} open ${open.word}`}
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="w-80">
        {open.proposals.map((proposal) => (
          <DropdownMenuLinkItem
            key={proposal.id}
            render={<Link {...proposalLink(proposal.id)} />}
            className="flex-col items-start gap-0.5"
          >
            <span className="font-medium wrap-anywhere">{proposal.title}</span>
            <span className="flex flex-wrap items-center gap-x-1.5 text-xs text-muted-foreground">
              <span>{actorText(proposal.actor)}</span>
              <RelativeTime iso={proposal.created_at} />
              {proposal.behind ? <span>Behind</span> : null}
            </span>
          </DropdownMenuLinkItem>
        ))}
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  )
}
