---
version: alpha
name: Observebase
description: SRE Platform for humans and agents. Calm neutral surfaces, one teal accent, colour for users, status and data.
colors:
  primary: "#0a7f86"
  primary-hover: "#086a70"
  on-primary: "#ffffff"
  primary-container: "#e0f4f4"
  on-primary-container: "#086a70"
  surface: "#ffffff"
  surface-raised: "#ffffff"
  surface-nav-active: "#ffffff"
  surface-chrome: "#f5f5f7"
  surface-workspace-mark: "#e9e9ee"
  surface-canvas: "#fafafb"
  surface-muted: "#f1f1f4"
  on-surface: "#0d0d12"
  on-surface-muted: "#5d5d68"
  outline: "#e4e4e9"
  chart-grid: "#ececf0"
  success: "#3d7a00"
  success-container: "#eaf5dc"
  warning: "#8a6100"
  warning-container: "#fbf0d6"
  error: "#c22f2f"
  error-container: "#fbe8e8"
  series-1: "#2a78d6"
  series-2: "#eb6834"
  series-3: "#19a472"
  series-4: "#c28400"
  series-5: "#c2409b"
  series-6: "#7b61d1"
  series-7: "#7c8594"
  series-8: "#9a6b3f"
  user-violet: "#e7e5fb"
  on-user-violet: "#3f39a8"
  user-rose: "#fde2ea"
  on-user-rose: "#9b1c45"
  user-amber: "#fdebc8"
  on-user-amber: "#7a4b00"
  user-sky: "#dbebfb"
  on-user-sky: "#14508f"
  user-lime: "#e3f2d1"
  on-user-lime: "#3a6212"
  user-plum: "#f3e0f5"
  on-user-plum: "#7a2585"
  primary-dark: "#2ab3b1"
  primary-hover-dark: "#40c4c1"
  on-primary-dark: "#04191a"
  primary-container-dark: "#12302f"
  on-primary-container-dark: "#5fd6d0"
  surface-dark: "#131417"
  surface-raised-dark: "#1a1b1f"
  surface-nav-active-dark: "#212327"
  surface-chrome-dark: "#0b0c0e"
  surface-workspace-mark-dark: "#25272c"
  surface-canvas-dark: "#0f1012"
  surface-muted-dark: "#25272c"
  on-surface-dark: "#ececf1"
  on-surface-muted-dark: "#a0a2ae"
  outline-dark: "#2e3036"
  chart-grid-dark: "#26282d"
  success-dark: "#86d43a"
  success-container-dark: "#1c2e10"
  warning-dark: "#fab219"
  warning-container-dark: "#3a2c0a"
  error-dark: "#ec6a6a"
  error-container-dark: "#331517"
  series-1-dark: "#4a94ee"
  series-2-dark: "#e8703c"
  series-3-dark: "#2bb583"
  series-4-dark: "#e0a01a"
  series-5-dark: "#dd66b6"
  series-6-dark: "#a08cf0"
  series-7-dark: "#939baa"
  series-8-dark: "#bd8c5e"
  user-violet-dark: "#2f2b63"
  on-user-violet-dark: "#c2bdfa"
  user-rose-dark: "#56192c"
  on-user-rose-dark: "#f9b3c7"
  user-amber-dark: "#4b3509"
  on-user-amber-dark: "#f5cf80"
  user-sky-dark: "#173a61"
  on-user-sky-dark: "#a9d0f7"
  user-lime-dark: "#2d4412"
  on-user-lime-dark: "#c3e298"
  user-plum-dark: "#491e4d"
  on-user-plum-dark: "#e8b3ee"
typography:
  headline-lg:
    fontFamily: Geist
    fontSize: 28px
    fontWeight: 600
    lineHeight: 1.2
    letterSpacing: -0.02em
  headline-md:
    fontFamily: Geist
    fontSize: 20px
    fontWeight: 600
    lineHeight: 1.3
    letterSpacing: -0.01em
  title-md:
    fontFamily: Geist
    fontSize: 16px
    fontWeight: 600
    lineHeight: 1.35
    letterSpacing: -0.01em
  title-sm:
    fontFamily: Geist
    fontSize: 14px
    fontWeight: 600
    lineHeight: 1.45
  body-lg:
    fontFamily: Geist
    fontSize: 15px
    fontWeight: 400
    lineHeight: 1.65
  body-md:
    fontFamily: Geist
    fontSize: 14px
    fontWeight: 400
    lineHeight: 1.45
  body-sm:
    fontFamily: Geist
    fontSize: 13px
    fontWeight: 400
    lineHeight: 1.45
  label-md:
    fontFamily: Geist
    fontSize: 13px
    fontWeight: 500
    lineHeight: 1.2
  label-sm:
    fontFamily: Geist
    fontSize: 12px
    fontWeight: 400
    lineHeight: 1.4
  label-xs:
    fontFamily: Geist
    fontSize: 11px
    fontWeight: 600
    lineHeight: 1.2
  metric:
    fontFamily: Geist
    fontSize: 28px
    fontWeight: 600
    lineHeight: 1.1
    letterSpacing: -0.02em
  code:
    fontFamily: Geist Mono
    fontSize: 13px
    fontWeight: 400
    lineHeight: 1.5
rounded:
  xs: 6px
  sm: 10px
  segment: 8px
  tile: 11px
  item: 11px
  md: 16px
  full: 9999px
spacing:
  xs: 4px
  sm: 8px
  md: 12px
  lg: 16px
  xl: 24px
  "2xl": 32px
  gutter: 24px
  gutter-phone: 16px
  gutter-card: 16px
  container: 1144px
  container-doc: 1040px
  container-reading: 720px
  side-panel: 384px
  header: 50px
  header-phone: 56px
  sidebar: 248px
components:
  button-primary:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    typography: "{typography.label-md}"
    rounded: "{rounded.sm}"
    height: "32px"
    padding: "0 12px"
  button-primary-hover:
    backgroundColor: "{colors.primary-hover}"
    textColor: "{colors.on-primary}"
  button-outline:
    backgroundColor: "{colors.surface-raised}"
    textColor: "{colors.on-surface}"
    typography: "{typography.label-md}"
    rounded: "{rounded.sm}"
    height: "32px"
    padding: "0 12px"
  button-outline-hover:
    backgroundColor: "{colors.surface-muted}"
    textColor: "{colors.on-surface}"
  button-ghost:
    backgroundColor: "transparent"
    textColor: "{colors.on-surface}"
    typography: "{typography.label-md}"
    rounded: "{rounded.sm}"
    height: "32px"
    padding: "0 12px"
  button-danger:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.error}"
    typography: "{typography.label-md}"
    rounded: "{rounded.sm}"
    height: "32px"
    padding: "0 12px"
  page:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.on-surface}"
    typography: "{typography.body-md}"
    padding: "{spacing.gutter}"
  sidebar:
    backgroundColor: "{colors.surface-chrome}"
    textColor: "{colors.on-surface}"
    width: "{spacing.sidebar}"
    padding: "{spacing.md}"
  sidebar-item-active:
    backgroundColor: "{colors.surface-nav-active}"
    textColor: "{colors.on-surface}"
    rounded: "{rounded.sm}"
    height: "32px"
  card:
    backgroundColor: "{colors.surface-raised}"
    textColor: "{colors.on-surface}"
    rounded: "{rounded.md}"
    padding: "{spacing.gutter-card}"
  card-inset:
    backgroundColor: "{colors.surface-canvas}"
    textColor: "{colors.on-surface}"
    rounded: "{rounded.md}"
    padding: "{spacing.md}"
  hint:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.on-surface-muted}"
    typography: "{typography.label-sm}"
  tab-active:
    backgroundColor: "{colors.surface-muted}"
    textColor: "{colors.on-surface}"
    rounded: "{rounded.sm}"
    height: "28px"
  mention:
    backgroundColor: "{colors.primary-container}"
    textColor: "{colors.on-primary-container}"
    rounded: "{rounded.xs}"
    padding: "0 3px"
  selection:
    backgroundColor: "{colors.primary-container}"
    textColor: "{colors.on-surface}"
  count:
    backgroundColor: "{colors.surface-muted}"
    textColor: "{colors.on-surface-muted}"
    typography: "{typography.label-xs}"
    rounded: "{rounded.full}"
    height: "18px"
    padding: "0 5px"
  unread-badge:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    typography: "{typography.label-xs}"
    rounded: "{rounded.full}"
    height: "18px"
    padding: "0 5px"
  agent-builtin:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    rounded: "{rounded.full}"
    size: "24px"
  agent-outside:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.on-surface}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-violet:
    backgroundColor: "{colors.user-violet}"
    textColor: "{colors.on-user-violet}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-rose:
    backgroundColor: "{colors.user-rose}"
    textColor: "{colors.on-user-rose}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-amber:
    backgroundColor: "{colors.user-amber}"
    textColor: "{colors.on-user-amber}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-sky:
    backgroundColor: "{colors.user-sky}"
    textColor: "{colors.on-user-sky}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-lime:
    backgroundColor: "{colors.user-lime}"
    textColor: "{colors.on-user-lime}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-plum:
    backgroundColor: "{colors.user-plum}"
    textColor: "{colors.on-user-plum}"
    rounded: "{rounded.full}"
    size: "24px"
  status-success:
    backgroundColor: "{colors.success-container}"
    textColor: "{colors.success}"
    rounded: "{rounded.xs}"
  status-warning:
    backgroundColor: "{colors.warning-container}"
    textColor: "{colors.warning}"
    rounded: "{rounded.xs}"
  status-error:
    backgroundColor: "{colors.error-container}"
    textColor: "{colors.error}"
    rounded: "{rounded.xs}"
  divider:
    backgroundColor: "{colors.outline}"
    height: "1px"
  chart-gridline:
    backgroundColor: "{colors.chart-grid}"
    height: "1px"
  chart-series-1:
    backgroundColor: "{colors.series-1}"
    height: "2px"
  chart-series-2:
    backgroundColor: "{colors.series-2}"
    height: "2px"
  chart-series-3:
    backgroundColor: "{colors.series-3}"
    height: "2px"
  chart-series-4:
    backgroundColor: "{colors.series-4}"
    height: "2px"
  chart-series-5:
    backgroundColor: "{colors.series-5}"
    height: "2px"
  chart-series-6:
    backgroundColor: "{colors.series-6}"
    height: "2px"
  chart-series-7:
    backgroundColor: "{colors.series-7}"
    height: "2px"
  chart-series-8:
    backgroundColor: "{colors.series-8}"
    height: "2px"
  button-primary-dark:
    backgroundColor: "{colors.primary-dark}"
    textColor: "{colors.on-primary-dark}"
    typography: "{typography.label-md}"
    rounded: "{rounded.sm}"
    height: "32px"
    padding: "0 12px"
  button-primary-hover-dark:
    backgroundColor: "{colors.primary-hover-dark}"
    textColor: "{colors.on-primary-dark}"
  button-outline-dark:
    backgroundColor: "{colors.surface-raised-dark}"
    textColor: "{colors.on-surface-dark}"
    typography: "{typography.label-md}"
    rounded: "{rounded.sm}"
    height: "32px"
    padding: "0 12px"
  button-outline-hover-dark:
    backgroundColor: "{colors.surface-muted-dark}"
    textColor: "{colors.on-surface-dark}"
  button-ghost-dark:
    backgroundColor: "transparent"
    textColor: "{colors.on-surface-dark}"
    typography: "{typography.label-md}"
    rounded: "{rounded.sm}"
    height: "32px"
    padding: "0 12px"
  button-danger-dark:
    backgroundColor: "{colors.surface-dark}"
    textColor: "{colors.error-dark}"
    typography: "{typography.label-md}"
    rounded: "{rounded.sm}"
    height: "32px"
    padding: "0 12px"
  page-dark:
    backgroundColor: "{colors.surface-dark}"
    textColor: "{colors.on-surface-dark}"
    typography: "{typography.body-md}"
    padding: "{spacing.gutter}"
  sidebar-dark:
    backgroundColor: "{colors.surface-chrome-dark}"
    textColor: "{colors.on-surface-dark}"
    width: "{spacing.sidebar}"
    padding: "{spacing.md}"
  sidebar-item-active-dark:
    backgroundColor: "{colors.surface-nav-active-dark}"
    textColor: "{colors.on-surface-dark}"
    rounded: "{rounded.sm}"
    height: "32px"
  card-dark:
    backgroundColor: "{colors.surface-raised-dark}"
    textColor: "{colors.on-surface-dark}"
    rounded: "{rounded.md}"
    padding: "{spacing.gutter-card}"
  card-inset-dark:
    backgroundColor: "{colors.surface-canvas-dark}"
    textColor: "{colors.on-surface-dark}"
    rounded: "{rounded.md}"
    padding: "{spacing.md}"
  hint-dark:
    backgroundColor: "{colors.surface-dark}"
    textColor: "{colors.on-surface-muted-dark}"
    typography: "{typography.label-sm}"
  tab-active-dark:
    backgroundColor: "{colors.surface-muted-dark}"
    textColor: "{colors.on-surface-dark}"
    rounded: "{rounded.xs}"
    height: "28px"
  mention-dark:
    backgroundColor: "{colors.primary-container-dark}"
    textColor: "{colors.on-primary-container-dark}"
    rounded: "{rounded.xs}"
    padding: "0 3px"
  selection-dark:
    backgroundColor: "{colors.primary-container-dark}"
    textColor: "{colors.on-surface-dark}"
  count-dark:
    backgroundColor: "{colors.surface-muted-dark}"
    textColor: "{colors.on-surface-muted-dark}"
    typography: "{typography.label-xs}"
    rounded: "{rounded.full}"
    height: "18px"
    padding: "0 5px"
  unread-badge-dark:
    backgroundColor: "{colors.primary-dark}"
    textColor: "{colors.on-primary-dark}"
    typography: "{typography.label-xs}"
    rounded: "{rounded.full}"
    height: "18px"
    padding: "0 5px"
  agent-builtin-dark:
    backgroundColor: "{colors.primary-dark}"
    textColor: "{colors.on-primary-dark}"
    rounded: "{rounded.full}"
    size: "24px"
  agent-outside-dark:
    backgroundColor: "{colors.surface-dark}"
    textColor: "{colors.on-surface-dark}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-violet-dark:
    backgroundColor: "{colors.user-violet-dark}"
    textColor: "{colors.on-user-violet-dark}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-rose-dark:
    backgroundColor: "{colors.user-rose-dark}"
    textColor: "{colors.on-user-rose-dark}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-amber-dark:
    backgroundColor: "{colors.user-amber-dark}"
    textColor: "{colors.on-user-amber-dark}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-sky-dark:
    backgroundColor: "{colors.user-sky-dark}"
    textColor: "{colors.on-user-sky-dark}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-lime-dark:
    backgroundColor: "{colors.user-lime-dark}"
    textColor: "{colors.on-user-lime-dark}"
    rounded: "{rounded.full}"
    size: "24px"
  avatar-plum-dark:
    backgroundColor: "{colors.user-plum-dark}"
    textColor: "{colors.on-user-plum-dark}"
    rounded: "{rounded.full}"
    size: "24px"
  status-success-dark:
    backgroundColor: "{colors.success-container-dark}"
    textColor: "{colors.success-dark}"
    rounded: "{rounded.xs}"
  status-warning-dark:
    backgroundColor: "{colors.warning-container-dark}"
    textColor: "{colors.warning-dark}"
    rounded: "{rounded.xs}"
  status-error-dark:
    backgroundColor: "{colors.error-container-dark}"
    textColor: "{colors.error-dark}"
    rounded: "{rounded.xs}"
  divider-dark:
    backgroundColor: "{colors.outline-dark}"
    height: "1px"
  chart-gridline-dark:
    backgroundColor: "{colors.chart-grid-dark}"
    height: "1px"
  chart-series-1-dark:
    backgroundColor: "{colors.series-1-dark}"
    height: "2px"
  chart-series-2-dark:
    backgroundColor: "{colors.series-2-dark}"
    height: "2px"
  chart-series-3-dark:
    backgroundColor: "{colors.series-3-dark}"
    height: "2px"
  chart-series-4-dark:
    backgroundColor: "{colors.series-4-dark}"
    height: "2px"
  chart-series-5-dark:
    backgroundColor: "{colors.series-5-dark}"
    height: "2px"
  chart-series-6-dark:
    backgroundColor: "{colors.series-6-dark}"
    height: "2px"
  chart-series-7-dark:
    backgroundColor: "{colors.series-7-dark}"
    height: "2px"
  chart-series-8-dark:
    backgroundColor: "{colors.series-8-dark}"
    height: "2px"
  composer:
    backgroundColor: "{colors.surface-raised}"
    textColor: "{colors.on-surface}"
    typography: "{typography.body-md}"
    rounded: "{rounded.md}"
    padding: "{spacing.md}"
  send-button:
    backgroundColor: "{colors.primary}"
    textColor: "{colors.on-primary}"
    rounded: "{rounded.sm}"
    size: "28px"
  side-panel:
    backgroundColor: "{colors.surface-raised}"
    textColor: "{colors.on-surface}"
    rounded: "{rounded.md}"
    width: "{spacing.side-panel}"
    padding: "{spacing.gutter-card}"
  input:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.on-surface}"
    typography: "{typography.body-md}"
    rounded: "{rounded.sm}"
    height: "32px"
    padding: "0 12px"
  chip:
    backgroundColor: "{colors.surface}"
    textColor: "{colors.on-surface-muted}"
    typography: "{typography.label-xs}"
    rounded: "{rounded.xs}"
    padding: "1px 6px"
  code-block:
    backgroundColor: "{colors.surface-canvas}"
    textColor: "{colors.on-surface}"
    typography: "{typography.code}"
    rounded: "{rounded.md}"
    padding: "{spacing.md}"
  page-title:
    textColor: "{colors.on-surface}"
    typography: "{typography.headline-md}"
  document-title:
    textColor: "{colors.on-surface}"
    typography: "{typography.headline-lg}"
  document-text:
    textColor: "{colors.on-surface}"
    typography: "{typography.body-lg}"
  section-title:
    textColor: "{colors.on-surface}"
    typography: "{typography.title-sm}"
  block-title:
    textColor: "{colors.on-surface}"
    typography: "{typography.title-md}"
  secondary-text:
    textColor: "{colors.on-surface}"
    typography: "{typography.body-sm}"
  stat-tile-value:
    textColor: "{colors.on-surface}"
    typography: "{typography.metric}"
---

# Observebase

## Overview

Observebase is an SRE Platform where users and agents work on the same pages: dashboards, observations, logs and traces.
The interface should feel like a shared notebook, not a control room.
It is calm, flat and mostly neutral, so that the three things that matter carry the colour: who did something, what state it is in, and the data itself.

Principles:

- **Everything has an author.** Every author is a round mark. Users are tinted, the built-in agent is filled with the accent, an outside agent is an ink outline, and it reads as "Ishan (via Claude Code)".
- **One accent.** Teal marks the single main action of a view and anything that is "yours to notice": a selection, a mention, an unread item, focus.
- **Colour is information.** If a colour does not say who, what state or which series, it should be neutral.
- **Flat.** White pages, 1px borders, no shadows, no gradients.
- **Write on the page.** Comments sit in the margin, suggestions are dashed until someone keeps them, and one composer serves both users and agents.

The wordmark is the mark and `Observebase` in Geist 600, in the text colour.
The built-in agent is called Observer in the interface. Users mention it as `@observer`.

Themes: light and dark are both first class. Every colour token has a light value and a `-dark` twin (`primary` and `primary-dark`). The format has no theme mechanism, so the suffix is the convention. Light is the default, and the app follows the system setting until the user chooses.

## Colors

The palette has five families. Use the token, never the hex.

### Accent

| Token                  | Light     | Dark      | Use                                                                       |
| ---------------------- | --------- | --------- | ------------------------------------------------------------------------- |
| `primary`              | `#0a7f86` | `#2ab3b1` | The one accent: main action, the built-in agent, selection, unread, focus |
| `primary-hover`        | `#086a70` | `#40c4c1` | Hover and pressed state of the accent                                     |
| `on-primary`           | `#ffffff` | `#04191a` | Text and icons on the accent                                              |
| `primary-container`    | `#e0f4f4` | `#12302f` | Mentions, highlighted text, a selected time range                         |
| `on-primary-container` | `#086a70` | `#5fd6d0` | Accent-coloured text on a surface or on the soft accent                   |

Use the accent for one filled button per page or card, the send button in a composer, links that start an agent run, and selection. Do not use it for decoration, headings or large fills.

### Surfaces and text

| Token                    | Light     | Dark      | Use                                                                                        |
| ------------------------ | --------- | --------- | ------------------------------------------------------------------------------------------ |
| `surface`                | `#ffffff` | `#131417` | The page                                                                                   |
| `surface-raised`         | `#ffffff` | `#1a1b1f` | Cards, panels, menus, outline buttons. Same as the page in light, one step lighter in dark |
| `surface-chrome`         | `#f5f5f7` | `#0b0c0e` | The sidebar                                                                                |
| `surface-nav-active`     | `#ffffff` | `#212327` | The active sidebar item                                                                    |
| `surface-workspace-mark` | `#e9e9ee` | `#25272c` | The square behind a workspace's letter                                                     |
| `surface-canvas`         | `#fafafb` | `#0f1012` | Inset areas: code, a hovered row                                                           |
| `surface-muted`          | `#f1f1f4` | `#25272c` | Active tab, hover fill                                                                     |
| `on-surface`             | `#0d0d12` | `#ececf1` | Text                                                                                       |
| `on-surface-muted`       | `#5d5d68` | `#a0a2ae` | Hints and secondary text                                                                   |
| `outline`                | `#e4e4e9` | `#2e3036` | Every 1px border                                                                           |
| `chart-grid`             | `#ececf0` | `#26282d` | Chart gridlines                                                                            |

Body text on any surface meets WCAG AA (4.5:1). Hints use `on-surface-muted`, which also meets AA on `surface`, `surface-chrome` and `surface-muted`.

### Status

| Token               | Light     | Dark      | Use                     |
| ------------------- | --------- | --------- | ----------------------- |
| `success`           | `#3d7a00` | `#86d43a` | Healthy, saved, allowed |
| `success-container` | `#eaf5dc` | `#1c2e10` | Background behind it    |
| `warning`           | `#8a6100` | `#fab219` | Waiting, needs a choice |
| `warning-container` | `#fbf0d6` | `#3a2c0a` | Background behind it    |
| `error`             | `#c22f2f` | `#ec6a6a` | Failed, destructive     |
| `error-container`   | `#fbe8e8` | `#331517` | Background behind it    |

Status always comes as an icon and a word, never as colour alone. Use the strong colour for the icon or the text, and the container colour only for a small badge behind it.

### Dark theme

Dark is its own palette, not the light one inverted.

- **Layers by lightness.** With no shadows, depth in dark comes from four steps: the sidebar is the darkest (`surface-chrome-dark`), then the page (`surface-dark`), then cards, panels and menus one step lighter (`surface-raised-dark`), and hover or active fills lighter again (`surface-muted-dark`). Inset areas such as code go darker than the page (`surface-canvas-dark`).
- **Softer text.** Text is an off-white, never pure white, and borders are a visible grey so cards hold their edge.
- **A calmer accent.** Filled buttons use a mid teal with near-black text. The brighter teal is kept for small things: links, the unread dot, a selection edge.
- **Brighter data.** Chart series and status colours are lifted so lines stay readable on a dark card. User tints become deep fills with light initials.
- Form controls and scrollbars use the dark colour scheme too.

### Chart series

| Token      | Light     | Dark      | Use          |
| ---------- | --------- | --------- | ------------ |
| `series-1` | `#2a78d6` | `#4a94ee` | First series |
| `series-2` | `#eb6834` | `#e8703c` | Second       |
| `series-3` | `#19a472` | `#2bb583` | Third        |
| `series-4` | `#c28400` | `#e0a01a` | Fourth       |
| `series-5` | `#c2409b` | `#dd66b6` | Fifth        |
| `series-6` | `#7b61d1` | `#a08cf0` | Sixth        |
| `series-7` | `#7c8594` | `#939baa` | Seventh      |
| `series-8` | `#9a6b3f` | `#bd8c5e` | Eighth       |

Series colours belong to data only: lines, bars, legend swatches. Assign them in order and never reuse them for buttons, status or users. Blue is `series-1`, which is why the accent is not blue. Status green leans yellow so it does not read as the teal accent.
Light series 3 and 4 are darker than the canvas values so every series keeps 3:1 contrast on a white card.
A chart never relies on colour alone: every series has a legend label.

### Users

| Tint          | Light fill and text     | Dark fill and text      |
| ------------- | ----------------------- | ----------------------- |
| `user-violet` | `#e7e5fb` and `#3f39a8` | `#2f2b63` and `#c2bdfa` |
| `user-rose`   | `#fde2ea` and `#9b1c45` | `#56192c` and `#f9b3c7` |
| `user-amber`  | `#fdebc8` and `#7a4b00` | `#4b3509` and `#f5cf80` |
| `user-sky`    | `#dbebfb` and `#14508f` | `#173a61` and `#a9d0f7` |
| `user-lime`   | `#e3f2d1` and `#3a6212` | `#2d4412` and `#c3e298` |
| `user-plum`   | `#f3e0f5` and `#7a2585` | `#491e4d` and `#e8b3ee` |

Each user gets one tint for their avatar, assigned in order when they join and kept everywhere. The tint is used for the avatar only. Agents never take a user tint.

## Typography

Geist for everything, Geist Mono for queries, JSON, ids and log lines.

| Token         | Size and weight | Use                                                    |
| ------------- | --------------- | ------------------------------------------------------ |
| `headline-lg` | 28, 600         | Title of a document page: an observation               |
| `headline-md` | 20, 600         | Title of an app page: Home, Inbox, Agents, a dashboard |
| `title-md`    | 16, 600         | A block or note title inside a list or a page          |
| `title-sm`    | 14, 600         | Section and card headings                              |
| `body-lg`     | 15, 400         | Text users write and read on a document page           |
| `body-md`     | 14, 400         | Default interface text                                 |
| `body-sm`     | 13, 400         | Secondary text, table cells, comments                  |
| `label-md`    | 13, 500         | Buttons, tabs, navigation                              |
| `label-sm`    | 12, 400         | Hints, timestamps, metadata                            |
| `label-xs`    | 11, 600         | Counts, chips, avatar initials                         |
| `metric`      | 28, 600         | The number on a stat tile, with tabular figures        |
| `code`        | 13, 400, mono   | Queries, diffs, log lines                              |

Sentence case everywhere. No uppercase labels. Weight carries hierarchy: 600 for titles and names, 500 for controls, 400 for the rest.

The 13, 11 and 10 px sizes are the theme classes `text-13`, `text-11` and `text-10`, never an arbitrary `text-[13px]`, and 12 px is `text-xs`.
Each carries a line height of the same parity as the font's 13, 11 and 10 px content height (19, 16 and 15 px), because Chrome drops a fractional half-leading and the text then sits up to a pixel above the middle of a button, tab or chip.
`src/source-rules.test.ts` fails on an arbitrary size from 10 to 13 px.

## Layout

A 4px base. The spacing scale is 4, 8, 12, 16, 24, 32.

- **Gutters.** The page gutter is `gutter` (24px), and `gutter-phone` (16px) under 900px. The top bar, the page title and the content share that left edge. Inside cards and panels the gutter is `gutter-card` (16px).
- **Widths.** Pages whose content is a table, a list or an explorer fill the content width, as the dashboards list does. A form or a single tool centres its column instead of leaving the right side empty: Preferences at 860px, Settings (its section menu with the form) and Import at 1080px. The shell's scroll area clips sideways, so a side panel sliding in never shows a horizontal scrollbar. Home and the chat pages centre a `container-reading` (720px) column. The side panel is always `side-panel` (384px). On Home the headings, row text and card edges all start on the column's left edge: a hover row outdents by its own 12px padding (`-mx-3`) so its fill reaches past the edge and its text does not.
- **Scrollbars.** They are thin, with no track, and a thumb of `muted-foreground` at 50% (`--scrollbar-thumb`). The thumb shows only in the area under the pointer or holding the focus, so side panels and dashboard panels that are not in use show none. The width stays reserved, so nothing moves when the thumb appears. The rule is in `index.css` for every scrolling area; do not style one on its own. A list that shows its own "more below" arrow, as the sidebar does, has no scrollbar at all (`no-scrollbar`). Every scroll area is also the positioning parent of what is inside it (a base rule in `src/index.css`), so hidden text for a screen reader scrolls with its content and never makes the page taller than the window.
- **Shell.** A grey sidebar (`sidebar`, 248px) and a white page. The page has a top bar with the breadcrumb on the left and page actions on the right. Collapsed, it is hidden and only its button stays, in the same spot in every state, with a dot when an open observation has something unread. Pointing at the button or at the left edge of the screen slides the sidebar over the page, which does not move; it closes when the pointer and the focus have left, or on Escape. Pressing the button opens it beside the page and keeps it open, on every page and at every width, also where it was hidden to make room; panels that no longer fit then take turns. Lists under a row stay closed until their arrow opens them. A header at the top left of a page leaves room for the button with `beside-toggle:pl-[52px]`.
- **Headers.** The header of a page and of every panel beside it is `header` high (50px), or `header-phone` (56px) under 900px, so their contents line up. It has no line under it. Use `h-header` and `narrow:h-header-phone`, never a padding or a height of your own. `DockHeader` does it for a panel: a 14px title, an optional 12px line under it and icon buttons, each cut with an ellipsis instead of wrapping.
- **Page title.** Every page's title sits in one place: the top row, after its parent links, in 14px semibold (`topRowTitleClass`), never repeated as a heading in the content. `PageHeader` puts it there and keeps an `sr-only` `h1`, visible only on a phone when the phone bar does not already show it. The title carries no tag or badge, such as a query language; the input-mode switch names the language.
- **Page header.** A page has a title and its actions, and no intro paragraph under the title. `PageHeader` takes no description, so a page cannot add one back. The docs explain the feature; the page shows the data. State the page needs, such as a count or a status, goes in a `Count` or a status label beside the title, the actions or the filter row. Context a user must know before acting, such as who can see the page or that nothing runs until they confirm, goes in one or two sentences in `PageHeader`'s `about`, an info button beside the title that opens on hover, focus or tap; never a description of what the feature is.
- **Control heights.** 32px for page actions, 28px inside cards and panels, 24px for dense icon buttons, 44px for touch targets on phones. Controls that share a row share one height: the time range, Refresh, Share, Activity, the proposals and More in a dashboard toolbar are all 32px, and their text sits on one line. A select inside a panel editor card, such as the datasource select of a query, is 28px.
- **Page and panel actions.** A header shows at most two action buttons, the ones people come to the page for, such as Pause and Run now on an agent. Everything else goes in the three-dot menu, `MoreActions`. A menu with more than about ten items groups the rarely used ones into submenus named by what they do. Time ranges, modes, status, the Inbox bell and Close do not count. The order is always the same: buttons with only an icon, then buttons with text, then the three-dot menu. Only the Inbox bell, at the far right of a page's header, and a panel's Close come after the menu. When something in the menu waits for a decision, the button shows a dot and says how many.
- **Dashboard top row.** The title and one status chip on the left, the tools on the right, on the same row at every width. The tools hold only things you act on, in this order: Activity, Refresh (its icon refreshes once, a joined arrow opens auto-refresh, and the interval shows beside the icon in `on-primary-container` only while it is on), the time range (with the time zone inside its picker, named on the button only when it is not the browser's), Share, the open proposals, More, a divider and the Inbox bell. The three-dot menu lists, in groups: Add panel, Add annotation and the annotation filter; Edit details, Duplicate, Pin and Open on sign-in; the submenus Display (TV mode, chart hover), Export (PDF, image) and Code (spec JSON, the guide); then Delete. The status chip (`StatusChip`) is the dashboard's state in one control: "Version 3" with a green dot when live, an amber dot and "Reconnecting" while live updates are down, a red error icon when a query fails with the count only in its tooltip, and "Version 2 of 3" in an amber outline with Back to latest on an older version; status words never take room in the row. One spacing: every control is 6px (`gap-1.5`) from the next, and a divider has the same 6px on each side. When room runs out the title gives way first (the view count, then the crumbs fold to "…", then "v3"), then labels drop to icons, then tools move into More through `top-row-fit.ts`.

Breakpoints:

| Width                                       | What changes                                                                                                                                                                                                                                  |
| ------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Room for 560px of page and every open panel | A thread is always right beside its chat and the trace is always the last panel, folding the sidebar when that makes the room. When only one of the two fits, the one opened last is shown. With no room for either the trace covers the page |
| Under 1200px                                | The sidebar hides behind its button                                                                                                                                                                                                           |
| Under 1100px                                | The side panel and margin comments drop below the content. Inbox shows the list alone                                                                                                                                                         |
| Under 900px                                 | The sidebar becomes a top bar. Stat tiles go two across, panels go full width, floating notes sit under their chart. The trace covers the page                                                                                                |

No page scrolls sideways at 390px. Tables scroll inside their own container.

## Elevation & Depth

There are no shadows. In light, depth comes from a 1px `outline` border and from the grey sidebar against the white page. In dark, it comes from the border and from the surface steps described under Colors.
No shadows, no blur, no overlays that dim the page. Menus and popovers are cards with a border.
Emphasis uses a stronger border: a selected panel or the active composer takes a 1px `on-surface` border, a selection takes the accent.

## Shapes

| Token     | Value | CSS               | Use                                                                       |
| --------- | ----- | ----------------- | ------------------------------------------------------------------------- |
| `xs`      | 6px   | `rounded-chip`    | Chips, tags, keyboard hints, mentions                                     |
| `sm`      | 10px  | `rounded-control` | Buttons, inputs, navigation items, the track of a segmented control       |
| `segment` | 8px   | `rounded-segment` | The items of a segmented control: the control radius less its 2px padding |
| `tile`    | 11px  | `rounded-tile`    | Observer mark tile                                                        |
| `item`    | 11px  | `rounded-item`    | Items inside a popup: the card radius less its border and padding         |
| `md`      | 16px  | `rounded-card`    | Cards, panels, composers, menus, dialogs                                  |
| `full`    | round | `rounded-full`    | User and agent avatars, counts, switches, status dots, feed separators    |

Every corner but `full` is a squircle: continuous curvature (`corner-shape: squircle`), so the curve starts gently instead of meeting the edge at a point.
`src/index.css` applies it to every element with a `rounded-*` class except `rounded-full`, so a component takes it from its radius class and never sets it by hand.
A browser without `corner-shape` draws the same radius as a plain round corner.
Corners a panel draws from its Spec, such as a canvas element's radius, keep the round shape the Spec asks for.

Nested rounded shapes are concentric: the inner radius is the outer radius minus the inset between them, so the gap looks even all round.
A segmented control is a 10px track with 2px padding around 8px items, a popup is a 16px card with 11px items inside its border and padding, and a shape never keeps the outer radius when it sits inside another.

Round means an author (a user or an agent) or a count. A 10px squircle means a control. Do not mix them.
A dashed 1.5px border means "suggested, not saved yet". A solid border means saved.

## Motion

Motion is rare and always has a reason: feedback, showing where something came from, making a state change legible, or bridging a change that would otherwise jump.
Nothing opened by a key moves, and nothing a user sees a hundred times a day moves.
Hover may change opacity only, in 120ms or less; a hover background appears at once.
A press scales an icon-only button to 0.96, and sinks a labelled button 1px, in 100ms with `--ease-out`.

There are two curves and two speeds.
`--ease-out` is `cubic-bezier(0.23, 1, 0.32, 1)` and pairs with `--duration-fast`, 150ms, for things that appear.
`--ease-panel` pairs with `--duration-panel`, 220ms, for panels, folds and page handoffs.
Every duration and curve is one of these tokens; the only bare number is 100ms, for a press and for an exit.
An exit is faster than its entrance, at 100ms, and nothing in the app runs longer than 300ms.

Only `transform` and `opacity` animate, and height for a fold.
Colours, borders, backgrounds and rings never transition: a focus border, a hover fill and a highlight appear and clear at once.
A highlight that should fade, such as a line that just arrived in the live tail, is a tinted layer whose opacity fades in `--duration-panel`.
Name the property every time; never `transition-all` or a bare `duration-*`.
Anything that grows in, a popup, a pin or a marker, starts at `scale(0.96)`, never from zero or from 0.9.
A popup grows from its trigger; a dialog grows from its centre.
A fold opens on `grid-template-rows` from `0fr` to `1fr` with opacity, in `--duration-panel` with `--ease-out`, and closes in 100ms; it moves the space, never the chart or table inside it.

Only what changed moves, so content present at first render appears without motion.
Something that arrives while the user watches fades in once, in `--duration-fast` with `--ease-out`, rising 4px: a run's answer when its live line ends, or a reply.
A panel a build adds only fades, because a chart never moves.
The row decides from the change it saw, such as working to finished, never from the data alone, so a reload shows the same answer still.
All of it sits under `motion-safe:`: with reduced motion the fade stays and the movement goes, and a spinner stands still.

What does not move: switching between Select, Comment and Ask, the highlight under the pointer, anything opened by a key, streamed agent text, a message entering a chat, flipping between an answer's versions, counts, badges and reactions, home's recent chats and saved prompts, and every chart, table and value drawn from data.
No shadows, no bounce.

## Components

- **Buttons.** Three types. `button-primary` is the one main action of a page or a card. `button-outline` is every other action. `button-ghost` is for quiet actions in toolbars and rows. `button-danger` is an outline button with error-coloured text. Page actions sit in the top bar on the right. Actions side by side share one type: Add to dashboard and Add to observation are both `button-outline`, and so are Columns and the line drawer's actions.
- **Icon-only buttons.** A button that shows only an icon is a `Button` with an `icon` size (`icon` 32px, `icon-sm` 28px, `icon-xs` 24px, `icon-touch` 44px on a phone), which is borderless and unfilled at rest, so it takes no variant.
  - It shows the `muted` background on hover and on keyboard focus, keeps the solid 2px `ring-ring` focus ring, and presses to `scale(0.96)`.
  - A pressed toggle or an open menu keeps the `muted` fill and never a border.
  - It carries the shared tooltip with its label. Its size follows the row it sits in: 32px beside page actions, 28px in a card or a panel, 24px in dense rows.
  - Where a label collapses to an icon the button becomes a 32px square like its neighbours and loses its border and fill the same way.
  - A copy button swaps its icon for a check with a short fade and scale. Only the send button keeps an accent fill, through `variant="default"`.
- **Composer.** One composer everywhere. Plain text is a comment, typing @ picks a user or an agent, and naming an agent starts a run. No button opens that list. While the text names no agent, a checkbox offers to send it to the agent that would answer ("Send to Observer"); once it names one, the checkbox is gone. It always sends with `send-button`, a 28px square accent button with an arrow.
  - Every box for writing a message or comment is a `MessageField`: it shows Markdown formatted while the user types and hides the marks until the caret is inside them.
  - Every full page with a composer at the bottom (Home, a chat, an agent's page, empty Agent Studio) mounts it in `ComposerDock`: an 820px centred column, 20px from the bottom, so moving between these pages never moves it.
  - Chips, and the selects in the chip row, are all 24px high.
  - The one-line field and the send button share one height and one centre line, so a one-line placeholder sits level with the button.
  - Nothing in the footer breaks across lines. When the recipient, model and send button do not fit, the footer wraps and the model and send button take the next line.
- **Avatars and agent marks.** `avatar-*` for users, `agent-builtin` for Observer, `agent-outside` for connected agents. Sizes are 20, 24 and 32. A byline shows one name and its mark; when an agent acted, a keyboard-focusable tooltip, one short line in a small pill above the name, says for whom: "Asked by Priya" (Observer), "Priya's agent", "Priya's custom agent", "A2A agent", "Via Cursor". A user's agent takes the agent mark in that user's tint.
- **Datasource logos.** Every list of datasources by name (the sidebar, the phone header, the Datasources table and the command palette) puts the official logo of the datasource type before the name, 14px, only through `DatasourceLogo` (`src/datasources/datasource-logo.tsx`), which serves each file from `src/datasources/logos/` unedited and swaps the OpenSearch mark for its dark variant in the dark theme. A list row shows no query language; its tooltip does. Section icons such as Logs, Traces and Metrics stay monochrome.
- **Mentions.** `mention` is the soft accent with accent text, for users and agents alike.
- **Selection.** A selected chart range or highlighted sentence takes `selection` with an accent edge. A small toolbar appears beside it: Comment, Ask @observer, Snapshot.
- **Suggestions.** A change proposed by an agent or a user appears in place with a dashed border and two buttons, Keep (primary) and Discard (outline).
- **Cards and panels.** `card` for content, `card-inset` for code and diffs, `side-panel` for the discussion or an editor beside the page.
- **Tabs and toggles.** The active item takes `tab-active`. Tabs are never filled with the accent. A tab list that does not fit its column wraps onto a second line instead of scrolling out of sight. Logs, Traces and Metrics share one input-mode switch, `InputModeToggle`: icon and word for Builder, the query language and Write a query; a mode that cannot be used says why. The switch has its own row, and the field or editor of the chosen mode starts on the row below it.
  - `Tabs` (`src/components/ui/tabs.tsx`) has two looks: `segmented` (the default) for switching a view in place, and `line`, only for the outer group when tabs nest.
  - A segmented control is a `muted` track, 28px high (32px beside the query field, 44px on a phone), with 2px padding and `rounded-control`.
  - Its items fill the track's height exactly, so the gap above and below is equal, and are `rounded-segment`.
  - The active item is `background` (`input` at 30% in dark), and nothing in a segmented control transitions or moves.
  - A `Count` in a tab takes its space from the trigger's gap, never its own margin, and in a segmented control it takes the `surface` fill and `border` edge on every item, because the track is also `surface-muted`.
  - The two hand-made radio groups, `InputModeToggle` and `EditorViewSwitch`, keep their radio semantics and share the same classes (`src/components/ui/segmented.ts`).
- **Unread.** An accent dot before the item and `unread-badge` for a count.
- **Chips.** One component, `Badge` (`src/components/ui/badge.tsx`), for every static label on a thing: a run kind, a state, a visibility, a language, an environment note. It is 24px high with a 1px transparent border, `rounded-chip`, 6px side padding, 12px text at weight 500 on a 16px line, and never wraps. It is `inline-flex items-center` with no vertical padding, so the 16px line sits 3px from the inner top and bottom, a whole-pixel offset that keeps the text centred on the box. A chip that is not a `Badge` is one that acts, such as a filter chip, a citation chip or a mention.
  - The variants are `muted` (the default), `accent` for things in progress or added, `ok`, `warning` and `critical` for status with an icon and a word, and `outline` for a label that needs an edge.
  - An icon inside is 12px and takes the text colour.
  - A chip that carries a longer value (an environment variable name, an id) takes `h-auto min-h-6` and keeps its text centred, never a fixed height with padding.
  - A chip in a dense list row, such as the inbox reason, is `h-5 text-11 leading-4`: its 16px line sits 1px from the inner top and bottom. A text size passed to a `Badge` removes its line height, so the line height goes after it.
  - An evidence citation, the label beside a figure and the button that opens it, is 16px high, 11px mono, from `citeChipClass` and `citeButtonClass` in `src/components/cite-chip.ts`. It is `inline-flex items-center` on a 16px line, never an inline span that takes its height from the font.
- **Counts.** One component, `Count` (`src/components/ui/count.tsx`), for every count of things: tabs, filter chips, buttons, headings and facets. It is 18px high and at least 18px wide, round, `label-xs` with tabular figures on a 16px line so the digits sit centred on the box, and never wraps.
  - The tone `neutral` (`count`) is for totals: `surface-muted` fill and `on-surface-muted` text. Inside a selected tab, chip or toggle, whose own fill is also `surface-muted`, it takes the `surface` fill and a `border` edge so it keeps its shape.
  - The tone `unread` (`unread-badge`) is for things waiting on the user.
  - Inline, it follows its label with a 6px gap and is centred on the label's line.
  - On an icon button it is `place="corner"`: 16px high, 10px figures, raised onto the icon's top right corner with a 2px `surface` ring between it and the glyph. It stays in the button's flow, so the button grows to fit the figures, keeps its height, and is the square icon button again at zero. The inbox bell caps at `99+`.
  - Filter tabs show `0` so the set of filters never shifts. An unread count hides at zero. A heading count hides at zero and the empty state speaks instead. One column never mixes `0` and `None`.
  - A measurement stays text: "71,996" lines, "N views in 30 days", "6 of 8". Numbers over 999 take thousands separators through `countText`. Pins on a canvas mark an author and are not counts.
- **Status.** `status-success`, `status-warning` and `status-error`, always with an icon and a word. The icon and the text share a baseline, so a status label lines up with the text beside it. A message that wraps keeps its icon on the first line, and one longer than its cell ends in an ellipsis.
- **Popups.** Select, Combobox, DropdownMenu and Popover share `src/components/ui/popup.ts`.
  - The popup is a card: 1px `border`, `rounded-card`, `popover` fill, no shadow, opened 4px from its trigger (`sideOffset`).
  - A list popup has 4px of padding and a 2px gap between items, so a selected or highlighted fill never touches the one below it. A Popover holds free-form content, so it keeps its own 10px padding and no item gap.
  - An item is 28px tall with `rounded-item` (11px, concentric with the 16px card), 13px text matching the trigger, and the `accent` fill for the highlighted item. A checked item shows a check at the right and no fill of its own.
  - An open sub-trigger keeps its fill only while its submenu is open, and the submenu closes when another item is highlighted, so one item is filled at a time.
  - A destructive item takes `text-destructive` and a soft destructive fill.
  - Motion is a fade plus a scale from 0.96, on opacity and transform only, under `motion-safe:`.
- **Selects.** A select is never an empty box. `SelectValue` shows its `placeholder`, which names the choice ("Choose a datasource") and defaults to "Select an option", or the absent label when none is a valid answer. A choice whose missing value means a real default shows that option (Graph style shows Area). The trigger truncates a long label with an ellipsis, and a trigger that shares a row with another shrinks (`min-w-0`) while the other sizes to its content. The popup is at least as wide as the trigger and grows to its longest option, up to 32rem; an option that is still cut gets a title with its full text.
- **Feed separators.** A new day in a chat, a discussion or the activity list, and the start of a thread's replies, is one component, `FeedSeparator` (`src/components/feed-separator.tsx`): a small outlined pill in the middle of a line.
- **Empty states.** One component, `EmptyState` (`src/components/empty-state.tsx`): a 13px medium title, a muted paragraph of at most 44ch, an optional action and an optional docs link, centred. Inside a page with no card of its own it takes `framed` for the card border. A time range in a sentence goes through `rangePhrase`, which carries its own preposition ("in the last hour", "so far today", "yesterday"), so write "No lines {phrase}." and never put "in" before it. A filter that is the only thing set (a state tab) never says "match these filters" and never offers Clear filters; it names what is empty ("No resolved observations yet.").
- **Bulk actions.** The bar for a selection replaces the list summary in the filter row, so choosing a row never moves the rows below it.
- **Settings rows.** Every row is at least 44px, so a copy button or a pill does not change the rhythm of a card. A row whose value is a block of content top-aligns its label (`block`). A settings card never shrinks inside a scrolling sheet, and a section description is capped at 600px so a two-button action stays beside it.
- **Unit inputs.** A unit sits inside the field, in `UnitInput` (`src/components/ui/unit-input.tsx`): an input group with the unit as a no-wrap addon, `prefix` before the number and `suffix` after it. Never a loose span beside an input. The unit leaves the label: "For", not "For (minutes)".
- **Field errors.** The message sits under its field in `FieldError` (`text-xs text-destructive`, `role="alert"`), and the field takes `invalidProps(id, message)`: `aria-invalid` for the error ring and `aria-describedby` for the message. The error clears the moment the value is valid. On submit, `focusFirstInvalid` moves focus to the first invalid field.
- **Field states.** Focus on an input, textarea, checkbox, radio or switch is one solid 2px `ring-ring`; the border does not change colour with it. An invalid field takes a `destructive` border and a faint `destructive` ring, and while it has focus the 2px ring is solid `destructive` instead of `ring-ring`, so the error stays visible while the user types. A field never transitions its colours.
- **Disabled with a reason.** A disabled action says why. `useDisabledReason(reason)` returns the `aria-describedby` and `title` props for the control and a muted `hint` to place beside it; a `null` reason adds nothing. A control that cannot act in a toolbar, such as the Sort select under live tail, says why in its tooltip. In a menu the label stays short and the reason sits on a second muted line under it, at most 14rem wide.
- **Alerts.** An inline notice is `Alert` (`src/components/ui/alert.tsx`): a 1px border, `rounded-card`, `card` fill, 14px text, an optional `AlertTitle` in medium weight over its `AlertDescription`. `variant="destructive"` is for a problem and colours both lines `destructive`; the default is for a note. An `AlertAction` pins one button to the top right. It has no icon, so the words and the colour carry it.
- **Toasts and skeletons.** A toast is `sonner`'s, styled in `src/components/ui/sonner.tsx` as a popup: `popover` fill, 1px `border`, `rounded-card`, no shadow. A `Skeleton` stands in for data on its way: `rounded-control`, a faint `foreground` fill, an opacity pulse under `motion-safe:`.
- **Drop targets.** A card that takes a dragged file shows a dashed `ring` border and a faint `ring` tint while a file is over the page, and its prompt reads "Drop to preview".
- **Disclosures.** A native `details` hides its marker and draws `ChevronRight`, rotated 90 degrees when open, as a block toggle does.
- **Search fields.** An input without a visible label has a placeholder naming it, and an optional filter says what empty means ("Any service").
- **Times.** A time a user reads is written on the clock of the dashboard's zone (a panel's own zone wins), never in UTC or as ISO unless that is the zone chosen. `shownTime`, `shownTimeSpan` and `shownZone` (`src/lib/shown-time.ts`) do it for any label, chip or caption, and a zone is named only when it is not the browser's. The time range fields show an absolute range as `YYYY-MM-DD HH:mm:ss` in that zone; ISO stays in the address.
- **Cut crumbs.** A breadcrumb that is cut shows its full text as a title, whether the shell or the page draws it (`titleCutCrumb`).
- **Agent answers.** An answer is plain text wherever it appears: no box, no label and no title. Numbers in the text open the trace panel at that evidence. Below it are at most two buttons, chosen by `answerButtons` in `src/chat/answer-buttons-model.ts`, and the line that opens the trace. The first button is filled only when it changes something.
- **Chat and observation width.** On a full page the conversation, and an observation, is up to `chat` wide (1100px) and its text stops at `message` (760px), because longer lines are harder to read. Tables, code and results start at the same left edge as the text and may use the whole width, then scroll inside. The composer keeps its 820px.
- **Who said it.** In a private chat the agent's messages have no avatar and no name, because the page already says which agent it is. Another person, an outside agent, and everyone in a shared discussion keep theirs. `SaidBy` in `src/chat/said-by.tsx` decides.
- **Message actions.** Hover or focus on a message shows one small bar at its top right corner, `MessageToolbar`, in every chat, discussion and thread. It holds the date and time, then the actions in this order: react, reply in thread, copy, edit, actions of the place such as Re-run or Add to page, and More. On touch screens the bar stays visible under the message.
- **Replying.** A message is answered in its thread, never in the main box. "Reply in thread" shows with the other actions of a message on hover or focus, opens the thread beside the conversation and puts the caret in its composer. What people write in a thread stays there, and the comment it started from gets one line with the first reply and the count. An agent's answer also shows in the main conversation.
- **Open trace.** The line that opens a trace is lit like an open thread, `primary-container` with `on-primary-container`, while its trace is open. The panel's title says where it came from in `on-primary-container`, "Run: from chat" or "Run:" and the thread's name, and a click on it goes to that line.
- **Evidence.** Charts, hypotheses, confidence, window and sources are only in the trace panel. Each chart there has one menu: Add to dashboard, Add to observation, Copy query.
- **Long attributes.** A name that does not fit its cell wraps at the dots and a value wraps to two lines, then ends in an ellipsis with its full text as a title.
- **Comboboxes.** Reaching the field selects its text, so typing replaces the shown label instead of appending to it.
- **Tables.** Tables are `DataGrid` (`src/components/data-grid/`). Action columns pin to the right and draw a 1px `border` line only while the grid scrolls sideways, so an action never clips. A status column is never narrower than 160px. A numeric column aligns its header and its values to the right. A cell that is cut shows its full text as a title (`TruncatedText`; `lines={2}` for names that may wrap once). Rows measure their own height once the data has laid out, never at a fixed 40px. A long table fills the rest of the page but at least 60% of the viewport.
- **Tables and paging.** Every table is a `DataGrid` with the `Pager` (`src/components/pager.tsx`) in its footer, passed as `pager`. Page sizes are 50, 100 and 250, and pages are numbered from `offset` and `total_count`; a datasource result with no exact total says "about" or "at least". A table on a route links each page through `page` and `page_size` in the address, and any other table uses buttons.
- **Charts.** Marks keep 3:1 against their card in both themes, and the edge time labels of a strip align inward. Lines 1.6px in `chart-series-*`, gridlines in `chart-gridline`, legends in mono `label-sm`.
- **Discard confirmations.** The Discard action of every confirmation is `button-danger` (`AlertDialogAction variant="destructive"`), whether it throws away panel edits, layout moves, JSON edits or typed text.
- **Dialog and sheet close.** The close button is a 28px `icon-sm` Button whose centre sits on the centre of the title's first line: 10px from the top and right of a dialog, 14px in a sheet. A dialog and an alert dialog fade and grow from `scale(0.96)`; a sheet fades and slides 40px; all under `motion-safe:`.
- **JSON errors.** A syntax error is written in the app's words with its line and column (`jsonSyntaxError`), never the browser's message, and the list sits above the editor so it stays in view.
- **Stat tiles.** The value is `metric` (28px) in a tile up to 160px tall. In a taller tile, such as a panel in View, it grows by a fifth of the extra height up to 144px, and the sparkline under it grows with it.

Dark components carry the `-dark` suffix and use the `-dark` colours.

## Do's and Don'ts

Do:

- Keep one filled accent button per page or card.
- Give every item an author mark and a byline.
- Pair every status colour with an icon and a word.
- Use the tokens for every colour, corner and gutter.
- Check both themes.

Don't:

- Don't use a series colour for anything that is not data, or the accent for data.
- Don't use shadows, gradients, blur or coloured left-border callouts.
- Don't use pills for buttons or tags. Round is for users, counts and feed separators.
- Don't use emoji, uppercase labels or more than two weights in one line.
- Don't tint agents with user colours, or draw any author as a square.
- Don't invent a fourth button type or a new corner size.
