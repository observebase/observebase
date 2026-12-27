import { componentSchemas } from "@/api/schema.zod.gen"
import type { components } from "@/api/schema.gen"

import { fixture, type Partially } from "./api-fixtures"

type RunQuestion = components["schemas"]["RunQuestion"]

export const whichService: RunQuestion["questions"][number] = {
  label: "Service",
  question: "Which one should I look into first?",
  options: [
    { label: "checkout", description: "Slow since 13:40", recommended: true },
    { label: "payment", description: "", recommended: false },
  ],
  multiple: false,
}

export const whichPanels: RunQuestion["questions"][number] = {
  label: "Panels",
  question: "What should the dashboard show?",
  options: [
    { label: "Error rate", description: "", recommended: false },
    { label: "Latency", description: "", recommended: false },
  ],
  multiple: true,
}

export const observerActor = fixture(componentSchemas.Actor, {
  kind: "agent",
  id: "observer",
  name: "Observer",
  origin: null,
  client: null,
  run_id: "r1",
  label: "Observer",
  acting_for: null,
  agent: { kind: "builtin", name: "Observer", client: null },
})

export function runQuestion(patch: Partially<RunQuestion> = {}): RunQuestion {
  return fixture(componentSchemas.RunQuestion, {
    id: "q1",
    run_id: "r1",
    state: "open",
    questions: [whichService],
    answers: [],
    reply: null,
    answered_by: null,
    asked_at: "2026-11-25T14:00:40Z",
    expires_at: "2026-12-02T14:00:40Z",
    settled_at: null,
    can_answer: true,
    ...patch,
  })
}
