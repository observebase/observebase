import { act, screen, within } from "@testing-library/react"
import type { UserEvent } from "@testing-library/user-event"

export async function openMenu(
  user: UserEvent,
  name: string | RegExp = "More actions",
  scope: HTMLElement = document.body
): Promise<void> {
  await user.click(await within(scope).findByRole("button", { name }))
  await screen.findByRole("menu")
}

export async function pickAction(
  user: UserEvent,
  item: string | RegExp,
  name?: string | RegExp,
  scope?: HTMLElement
): Promise<void> {
  await openMenu(user, name, scope)
  await user.click(await screen.findByRole("menuitem", { name: item }))
}

export async function pickFromSubmenu(
  user: UserEvent,
  submenu: string,
  item: string | RegExp,
  role: "menuitem" | "menuitemradio" = "menuitem"
): Promise<void> {
  await pickAction(user, submenu)
  const found = await screen.findByRole(role, { name: item })
  act(() => {
    found.focus()
  })
  await user.keyboard("{Enter}")
}
