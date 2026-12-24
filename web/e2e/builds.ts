import { expect, type Page } from "@playwright/test"

import { fixturePrompt } from "./activity"

const id = "[0-9a-f-]{36}"

export async function askFromHome(page: Page, fixture: string) {
  await page.goto("/")
  await page
    .getByRole("textbox", { name: "Message the agent" })
    .fill(fixturePrompt(fixture))
  await page.getByRole("button", { name: "Send", exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/chats/${id}$`))
}

export async function followBuild(page: Page, prompt: string) {
  const chat = page.getByRole("complementary", { name: "Chat" })
  await expect(page).toHaveURL(new RegExp(`/b/${id}$`), { timeout: 60_000 })
  await expect(page.locator("article[data-panel-id]").first()).toBeVisible()
  await expect(chat.getByText(prompt).first()).toBeVisible()

  await expect(page).toHaveURL(
    new RegExp(`/d/${id}(/[^?]*)?\\?(?=.*tab=chat)(?=.*chat=${id})`),
    { timeout: 60_000 }
  )
  await expect(page.getByRole("tab", { name: "Chat" })).toHaveAttribute(
    "aria-selected",
    "true"
  )
  await expect(page.getByText(prompt).first()).toBeVisible()
}
