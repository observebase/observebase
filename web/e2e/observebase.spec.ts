import type { Page } from "@playwright/test"

import { agentSpec, fixturePrompt } from "./activity"
import { createDashboard, loadSpec, uniqueTitle } from "./api"
import { askFromHome, followBuild } from "./builds"
import { expectPanelsReady, panel } from "./dashboards"
import { expect, test } from "./fixtures"

test("a dashboard asked for on Home is built live with its chat beside it", async ({
  page,
}) => {
  const fixture = "observebase-red-metrics.json"
  await askFromHome(page, fixture)
  await followBuild(page, fixturePrompt(fixture))
  for (const title of [
    "Request rate by route",
    "Requests by status",
    "p99 latency by route",
  ]) {
    await expect(panel(page, title)).toBeVisible()
  }
  await expectPanelsReady(page)
})

test("a request an existing dashboard covers points to it instead of building", async ({
  page,
  request,
}) => {
  const title = "Payment gateway latency"
  await createDashboard(request, { ...loadSpec("overview"), title })

  await askFromHome(page, "observebase-already-exists.json")
  await expect(
    page.getByText("This already exists, so nothing new was built.")
  ).toBeVisible({ timeout: 60_000 })
  await expect(
    page.getByRole("button", { name: "Build a new one anyway" })
  ).toBeVisible()
  await expect(page).toHaveURL(/\/chats\//)

  await page.getByRole("link", { name: "Open dashboard" }).click()
  await expect(page).toHaveURL(/\/d\/[0-9a-f-]{36}/)
  await expect(
    page.getByRole("heading", { level: 1, name: title })
  ).toBeVisible()
})

async function askAbout(page: Page, dashboard: string, fixture: string) {
  await page.goto(`/ask?dashboard=${dashboard}`)
  await expect(
    page.getByRole("listitem", { name: /^Dashboard: / })
  ).toBeVisible()
  await page
    .getByRole("textbox", { name: "Message the agent" })
    .fill(fixturePrompt(fixture))
  await page.getByRole("button", { name: "Send", exact: true }).click()
  await expect(page).toHaveURL(/\/chats\/[0-9a-f-]{36}$/)
}

async function sendInChat(page: Page, fixture: string) {
  await page
    .getByRole("textbox", { name: "Message the agent" })
    .fill(fixturePrompt(fixture))
  await page.getByRole("button", { name: "Send", exact: true }).click()
}

test("follow-ups in a dashboard's chat build one unsaved draft that saves as one version", async ({
  page,
  request,
}) => {
  const title = uniqueTitle("E2E changed")
  const { id } = await createDashboard(request, { ...agentSpec(), title })
  const onDashboard = new RegExp(`/d/${id}`)
  await askAbout(page, id, "followup-p99-panel.json")
  const chat = page.url()
  await expect(page).toHaveURL(onDashboard, { timeout: 60_000 })
  const bar = page.getByRole("region", { name: "Unsaved changes" })
  await expect(bar).toBeVisible()
  await expect(bar.getByText(/^Changed, not saved/)).toBeVisible()
  await expect(panel(page, "p99 latency")).toBeVisible()
  await expect(page.getByText("Opened a proposal")).toHaveCount(0)

  await page.goto(chat)
  await sendInChat(page, "followup-p50-panel.json")
  await expect(page).toHaveURL(onDashboard, { timeout: 60_000 })
  await expect(bar).toBeVisible()
  await expect(panel(page, "p99 latency")).toBeVisible()
  await expect(panel(page, "p50 latency")).toBeVisible()
  await expect(
    page.getByText("Changed, continued in a later step")
  ).toBeVisible()

  await bar.getByRole("button", { name: "Save as version 2" }).click()
  await expect(bar).toHaveCount(0)
  await expect(panel(page, "p50 latency")).toBeVisible()

  const saved = await request.get(`/api/v1/dashboards/${id}`)
  expect(saved.status()).toBe(200)
  const body = (await saved.json()) as {
    dashboard: { latest_version: number }
    draft?: unknown
  }
  expect(body.dashboard.latest_version).toBe(2)
  expect(body.draft ?? null).toBeNull()
})
