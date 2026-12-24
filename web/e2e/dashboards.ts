import { expect, type Page } from "@playwright/test"

export async function openDashboard(page: Page, id: string, search = "") {
  await page.goto(`/d/${id}${search}`)
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible({
    timeout: 15_000,
  })
}

export function panel(page: Page, title: string) {
  return page.getByRole("article", { name: title })
}

export async function expectPanelsReady(page: Page) {
  const panels = page.locator("article[data-panel-id]")
  await panels.first().waitFor({ state: "attached" })
  const count = await panels.count()
  expect(count).toBeGreaterThan(0)
  for (let index = 0; index < count; index++) {
    const item = panels.nth(index)
    await item.scrollIntoViewIfNeeded()
    await expect(item).toHaveAttribute("data-state", "ready", {
      timeout: 30_000,
    })
  }
  await expect(page.getByText("No data")).toHaveCount(0)
}
