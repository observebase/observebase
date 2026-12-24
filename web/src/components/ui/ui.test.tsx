import { useState } from "react"
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"

import { TruncatedText } from "@/components/data-grid/truncated-text"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "./alert-dialog"
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxCollection,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxGroup,
  ComboboxInput,
  ComboboxItem,
  ComboboxLabel,
  ComboboxList,
  ComboboxSeparator,
  ComboboxValue,
  useComboboxAnchor,
} from "./combobox"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "./dialog"
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuLinkItem,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from "./dropdown-menu"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
  InputGroupText,
} from "./input-group"
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from "./popover"
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "./sheet"

const services = ["checkout", "cart", "search"]

describe("Combobox", () => {
  it("filters grouped options and says when nothing matches", async () => {
    const user = userEvent.setup()
    render(
      <Combobox items={[{ value: "Services", items: services }]}>
        <ComboboxInput
          aria-label="Service"
          showClear
          clearLabel="Clear service"
        />
        <ComboboxContent>
          <ComboboxEmpty>No service matches.</ComboboxEmpty>
          <ComboboxList>
            {(group: { value: string; items: string[] }) => (
              <ComboboxGroup key={group.value} items={group.items}>
                <ComboboxLabel>{group.value}</ComboboxLabel>
                <ComboboxCollection>
                  {(item: string) => (
                    <ComboboxItem key={item} value={item}>
                      {item}
                    </ComboboxItem>
                  )}
                </ComboboxCollection>
                <ComboboxSeparator />
              </ComboboxGroup>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
    )
    const input = screen.getByRole("combobox", { name: "Service" })
    await user.click(screen.getByRole("button", { name: "Show options" }))
    expect(
      await screen.findByRole("option", { name: "cart" })
    ).toBeInTheDocument()
    expect(screen.getByText("Services")).toBeInTheDocument()
    await user.type(input, "zzz")
    expect(await screen.findByText("No service matches.")).toBeInTheDocument()
    await user.clear(input)
    await user.type(input, "ca")
    await user.click(await screen.findByRole("option", { name: "cart" }))
    expect(input).toHaveValue("cart")
  })

  it("adds and removes chips for several values", async () => {
    const user = userEvent.setup()
    function Chips() {
      const anchor = useComboboxAnchor()
      const [value, setValue] = useState<string[]>(["checkout"])
      return (
        <Combobox
          items={services}
          multiple
          value={value}
          onValueChange={setValue}
        >
          <ComboboxChips ref={anchor}>
            <ComboboxValue>
              {value.map((item) => (
                <ComboboxChip key={item} removeLabel={`Remove ${item}`}>
                  {item}
                </ComboboxChip>
              ))}
            </ComboboxValue>
            <ComboboxChipsInput aria-label="Services" />
          </ComboboxChips>
          <ComboboxContent anchor={anchor}>
            <ComboboxList>
              {(item: string) => (
                <ComboboxItem key={item} value={item}>
                  {item}
                </ComboboxItem>
              )}
            </ComboboxList>
          </ComboboxContent>
        </Combobox>
      )
    }
    render(<Chips />)
    const input = screen.getByRole("combobox", { name: "Services" })
    await user.type(input, "sea")
    await user.click(await screen.findByRole("option", { name: "search" }))
    expect(
      screen.getByRole("button", { name: "Remove search" })
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Remove checkout" }))
    expect(
      screen.queryByRole("button", { name: "Remove checkout" })
    ).not.toBeInTheDocument()
  })
})

describe("dialogs", () => {
  it("opens a dialog with a close button", async () => {
    const user = userEvent.setup()
    render(
      <Dialog>
        <DialogTrigger>Open dialog</DialogTrigger>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Rename</DialogTitle>
            <DialogDescription>Pick a new name.</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <button type="button">Done</button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    )
    await user.click(screen.getByRole("button", { name: "Open dialog" }))
    const dialog = await screen.findByRole("dialog", { name: "Rename" })
    expect(dialog).toHaveAccessibleDescription("Pick a new name.")
    await user.click(within(dialog).getByRole("button", { name: "Close" }))
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
    })
  })

  it("asks before a destructive action", async () => {
    const user = userEvent.setup()
    render(
      <AlertDialog defaultOpen>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Delete it?</AlertDialogTitle>
            <AlertDialogDescription>
              It cannot come back.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Keep</AlertDialogCancel>
            <AlertDialogAction>Delete for good</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    )
    const dialog = await screen.findByRole("alertdialog", {
      name: "Delete it?",
    })
    await user.click(within(dialog).getByRole("button", { name: "Keep" }))
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument()
    })
  })

  it("opens a sheet with its own close button", async () => {
    const user = userEvent.setup()
    render(
      <Sheet>
        <SheetTrigger>Controls</SheetTrigger>
        <SheetContent side="bottom">
          <SheetHeader>
            <SheetTitle>Controls</SheetTitle>
            <SheetDescription>Time range and variables.</SheetDescription>
          </SheetHeader>
          <SheetClose>Done</SheetClose>
        </SheetContent>
      </Sheet>
    )
    await user.click(screen.getByRole("button", { name: "Controls" }))
    const sheet = await screen.findByRole("dialog", { name: "Controls" })
    expect(sheet).toHaveAttribute("data-side", "bottom")
    await user.click(within(sheet).getByRole("button", { name: "Close" }))
    await waitFor(() => {
      expect(screen.queryByRole("dialog")).not.toBeInTheDocument()
    })
  })

  it("opens a popover with a title", async () => {
    const user = userEvent.setup()
    render(
      <Popover>
        <PopoverTrigger>Details</PopoverTrigger>
        <PopoverContent>
          <PopoverTitle>About</PopoverTitle>
        </PopoverContent>
      </Popover>
    )
    await user.click(screen.getByRole("button", { name: "Details" }))
    expect(
      await screen.findByRole("dialog", { name: "About" })
    ).toBeInTheDocument()
  })
})

describe("menus and navigation", () => {
  it("shows grouped, checkable and link items", async () => {
    const user = userEvent.setup()
    render(
      <DropdownMenu>
        <DropdownMenuTrigger>Options</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuGroup>
            <DropdownMenuLabel>View</DropdownMenuLabel>
            <DropdownMenuCheckboxItem checked>
              Wrap lines
              <DropdownMenuShortcut>W</DropdownMenuShortcut>
            </DropdownMenuCheckboxItem>
            <DropdownMenuLinkItem render={<a href="/docs" />}>
              Docs
            </DropdownMenuLinkItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    )
    await user.click(screen.getByRole("button", { name: "Options" }))
    expect(
      await screen.findByRole("menuitemcheckbox", { name: /Wrap lines/ })
    ).toHaveAttribute("aria-checked", "true")
    expect(screen.getByText("View")).toBeInTheDocument()
    expect(screen.getByRole("menuitem", { name: "Docs" })).toHaveAttribute(
      "href",
      "/docs"
    )
  })
})

describe("input group and truncated text", () => {
  it("focuses the input when its addon is clicked", async () => {
    const user = userEvent.setup()
    render(
      <InputGroup>
        <InputGroupInput aria-label="Search" />
        <InputGroupAddon>
          <InputGroupText>in logs</InputGroupText>
        </InputGroupAddon>
        <InputGroupAddon align="inline-end">
          <button type="button">Send</button>
        </InputGroupAddon>
      </InputGroup>
    )
    await user.click(screen.getByText("in logs"))
    expect(screen.getByRole("textbox", { name: "Search" })).toHaveFocus()
    await user.tab()
    await user.click(screen.getByRole("button", { name: "Send" }))
    expect(screen.getByRole("textbox", { name: "Search" })).not.toHaveFocus()
  })

  it("shows the full text as a title only while it is cut", () => {
    render(<TruncatedText>checkout-service-latency</TruncatedText>)
    const text = screen.getByText("checkout-service-latency")
    Object.defineProperty(text, "scrollWidth", {
      configurable: true,
      value: 300,
    })
    Object.defineProperty(text, "clientWidth", {
      configurable: true,
      value: 100,
    })
    act(() => {
      fireEvent.pointerEnter(text)
    })
    expect(text).toHaveAttribute("title", "checkout-service-latency")
    Object.defineProperty(text, "scrollWidth", {
      configurable: true,
      value: 100,
    })
    act(() => {
      fireEvent.pointerEnter(text)
    })
    expect(text).not.toHaveAttribute("title")
  })

  it("shows the full text as a title when a clamped block is cut short", () => {
    render(
      <TruncatedText lines={2}>Platform engineering / payments</TruncatedText>
    )
    const text = screen.getByText("Platform engineering / payments")
    expect(text).toHaveClass("line-clamp-2")
    Object.defineProperty(text, "scrollHeight", {
      configurable: true,
      value: 60,
    })
    Object.defineProperty(text, "clientHeight", {
      configurable: true,
      value: 40,
    })
    act(() => {
      fireEvent.pointerEnter(text)
    })
    expect(text).toHaveAttribute("title", "Platform engineering / payments")
  })
})

describe("popup items", () => {
  it("keeps a gap between menu items so fills never touch", async () => {
    const user = userEvent.setup()
    render(
      <DropdownMenu>
        <DropdownMenuTrigger>Options</DropdownMenuTrigger>
        <DropdownMenuContent>
          <DropdownMenuGroup>
            <DropdownMenuLabel>View</DropdownMenuLabel>
            <DropdownMenuCheckboxItem checked>Wrap</DropdownMenuCheckboxItem>
            <DropdownMenuCheckboxItem>Dense</DropdownMenuCheckboxItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    )
    await user.click(screen.getByRole("button", { name: "Options" }))
    const wrap = await screen.findByRole("menuitemcheckbox", { name: "Wrap" })
    expect(wrap.parentElement).toHaveClass("gap-0.5")
    expect(wrap.closest("[role=menu]")).toHaveClass("p-1")
    expect(wrap).toHaveClass("rounded-item")
  })
})
