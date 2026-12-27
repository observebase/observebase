import { createFileRoute } from "@tanstack/react-router"

import { NewKnowledgePage } from "@/knowledge/new-knowledge-page"

export const Route = createFileRoute("/_authed/_shell/knowledge/new")({
  staticData: {
    crumbs: [{ label: "Knowledge Base", to: "/knowledge" }],
    pageTitle: true,
  },
  component: NewKnowledgePage,
})
