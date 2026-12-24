import { describe, expect, test } from "bun:test"
import { join } from "node:path"
import { investigateBody } from "../src/prompts/run"
import {
  classify,
  full,
  type Question,
  type Task,
  taskName,
  tasks,
  words,
} from "../src/route/route"
import { fixtureDir } from "./harness"

type Cases = {
  types: string[]
  classify: { text: string; want: Task }[]
  shape: { name: string; question: Question; want: Task }[]
}

type TaskTools = {
  all: string[]
  cases: {
    task: Task
    subject: { dashboard: boolean; observation: boolean }
    want: string[]
  }[]
}

const cases = (await Bun.file(
  join(fixtureDir, "route", "cases.json")
).json()) as Cases
const taskTools = (await Bun.file(
  join(
    import.meta.dir,
    "..",
    "..",
    "spec",
    "examples",
    "agent",
    "route",
    "task-tools.json"
  )
).json()) as TaskTools

describe("a question is routed by its words", () => {
  test.each(cases.classify.map((c) => [c.text, c.want] as const))(
    "%p is %p",
    (text, want) => {
      expect(classify({ investigation: true, types: cases.types, text })).toBe(
        want
      )
    }
  )
})

describe("a question is routed by what it is asked on", () => {
  test.each(cases.shape.map((c) => [c.name, c] as const))("%s", (_, c) => {
    expect(classify(c.question)).toBe(c.want)
  })
})

describe("a request to find or list is routed to the search task", () => {
  test.each([
    "show me the error lines from pod cart-7",
    "find the slowest traces of checkout",
    "list the error logs of cart",
    "only the error lines from pod cart-7",
    "which pods are slowest to start",
  ])("%p", (text) => {
    expect(classify({ text })).toBe("search")
  })

  test.each([
    "why did the checkout logs fill with errors",
    "how do I find the slowest traces",
    "how are the error logs of cart produced",
    "what is the p99 latency of cart",
  ])("%p stays out of it", (text) => {
    expect(classify({ text })).not.toBe("search")
  })

  test("a find that names no logs, traces or numbers is not a search", () => {
    expect(classify({ text: "find checkout" })).toBe(full)
  })
})

describe("a search run is routed to the search task", () => {
  test.each([
    "show me the error lines from pod cart-7",
    "why did checkout fail",
    "list the slowest traces",
  ])("%p", (text) => {
    expect(classify({ investigation: false, search: true, text })).toBe(
      "search"
    )
  })

  test("the same words in a run that is not a search stay on their signal task", () => {
    expect(
      classify({
        search: false,
        text: "show me the error logs of the cart service",
      })
    ).toBe("logs")
  })
})

test("the classifier's words are the shared list the web reads", async () => {
  const shared: unknown = await Bun.file(
    join(import.meta.dir, "..", "..", "spec", "route", "words.json")
  ).json()
  expect(shared).toEqual(words)
})

test("the full run is named full", () => {
  expect(taskName(full)).toBe("full")
  expect(taskName("logs")).toBe("logs")
})

describe("the task types match the server's narrowing", () => {
  test("every task type the server narrows is one the harness routes to", () => {
    const served = [...new Set(taskTools.cases.map((c) => c.task))].toSorted()
    expect(served).toEqual([full, ...tasks].toSorted() as Task[])
  })

  test("the full run is offered every tool but the one that widens a narrowed run", () => {
    for (const c of taskTools.cases.filter((c) => c.task === full)) {
      expect(c.want.toSorted()).toEqual(
        taskTools.all.filter((name) => name !== "list_more_tools").toSorted()
      )
    }
  })

  const named = (text: string) =>
    [...text.matchAll(/`([a-z_]+)`/g)]
      .map((m) => m[1] ?? "")
      .filter((name) => taskTools.all.includes(name))

  test.each(tasks.map((t) => [t] as const))(
    "every tool the %s playbook names is offered to its runs",
    (task) => {
      const body = investigateBody({
        task,
        facts: false,
        ledger: false,
        code: false,
      })
      const offered =
        taskTools.cases.find((c) => c.task === task && c.subject.dashboard)
          ?.want ?? []
      expect(named(body).filter((name) => !offered.includes(name))).toEqual([])
    }
  )

  test("the sweep reads only tools the server offers", () => {
    const sweepReads = [
      "list_services",
      "list_metrics",
      "trace_stats",
      "trace_error_origins",
      "log_patterns",
      "list_annotations",
    ]
    expect(sweepReads.filter((name) => !taskTools.all.includes(name))).toEqual(
      []
    )
  })
})
