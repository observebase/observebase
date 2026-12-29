import type { Page } from "@playwright/test"

import { agentSpec, fixturePrompt } from "./activity"
import { createDashboard, uniqueTitle } from "./api"
import { askFromHome } from "./builds"
import { expect, test } from "./fixtures"

async function openThread(page: Page, title: string) {
  await page
    .getByRole("article", { name: /^Observer,/ })
    .getByRole("link", { name: `Open thread: ${title}` })
    .click()
}

test("an investigation about a dashboard ends in a finding kept as an observation", async ({
  page,
  request,
}) => {
  const title = uniqueTitle("E2E investigated")
  const { id } = await createDashboard(request, { ...agentSpec(), title })

  await page.goto(`/ask?dashboard=${id}`)
  await expect(
    page.getByRole("listitem", { name: `Dashboard: ${title}` })
  ).toBeVisible()
  await page
    .getByRole("textbox", { name: "Message the agent" })
    .fill(`/investigate ${fixturePrompt("ask-p99.json")}`)
  await page.getByRole("button", { name: "Send", exact: true }).click()

  await expect(page).toHaveURL(/\/chats\/[0-9a-f-]{36}$/)
  await expect(
    page
      .getByRole("article", { name: /^Observer,/ })
      .getByText(
        "The dashboard has no latency panel, so p99 latency is not shown anywhere."
      )
  ).toBeVisible({ timeout: 60_000 })

  await openThread(page, "No p99 latency panel yet")
  await page.getByRole("button", { name: "Save to observation" }).last().click()
  await expect(page).toHaveURL(/\/o\/[0-9a-f-]{36}$/)
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "No p99 latency panel yet"
  )
})

test("a question that needs an investigation becomes one", async ({ page }) => {
  await askFromHome(page, "observebase-compare-weeks.json")
  await expect(
    page
      .getByRole("article", { name: /^Observer,/ })
      .getByText("The shop has no data from last week")
  ).toBeVisible({ timeout: 60_000 })
  await openThread(page, "Checkout traffic cannot be compared yet")
  await page
    .getByRole("button", { name: / steps?$/ })
    .last()
    .click()
  await expect(page.getByText("Changed to an investigation")).toBeVisible()
})
