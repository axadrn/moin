# moin design

One product in two places: the website and the CLI. They share these
rules. Change a token here and in the code at once.

## Character

**Native.** It should feel like an Apple system app (Settings, Music, Finder
in iOS and macOS), not a website and not a dashboard template.

- **Calm.** One big answer per page, one primary button, the rest quiet.
  Few words: a title, the content, a button. A sentence only when nothing
  else says what happens. The app explains itself; the docs explain ideas.
- **Sharp corners.** Warm Vintage Inverted uses `--radius: 0px` everywhere (`--radius-sm`, `--radius-md`, `--radius-lg`, `--radius-pill` all resolve to `0px`); only status dots stay circular (`--radius-round: 9999px`).
- **Light (Warm Vintage):** ground `#f6f4ef`, card `#fbfaf6`, text `#1c1b18`, muted surface `#ece9e1`, secondary text `#6b685f`. **Dark (Inverted):** ground `#141413`, card `#1c1b19`, text `#eae7df`, muted surface `#262522`, secondary text `#9a968b`. Both are first-class.
- **Monochrome brand.** Color only carries meaning: green live (`#2f7d4c` light / `#63b57f` dark), amber running (`#a66d1f` light / `#d9a441` dark), red failed (`#b83b32` light / `#e06c62` dark). The primary action is inverted ink (`#1c1b18` on `#fbfaf6` in light, `#eae7df` on `#141413` in dark); every other button uses the muted surface. One primary per page.
- **Alive.** Live dots stay crisp and still, running states blink, changes swap in
  place without layout jumps. Reduced motion turns it off.
- **Phone first.** Every page works with a thumb: 44 px targets, no
  sideways scrolling.
- Real product, real output. `site/` and `moin web` share one flat, sharp-edged navbar (`3.5rem` high, `1px solid var(--border)` bottom divider, no floating shadow box).
- **The harbor.** moin is Hamburg, and shipping containers are app
  containers. The landing page may draw that, as hand-built SVG only (no
  generated images): simple containers (a steel face and its ribs) with
  the app they carry stencilled big, like `postgres`. Grays from the tokens
  draw the scene, the user's app in ink; color stays status
  and long flat shadows give depth. `moin` appears only in the logo, never
  on a ship or a container. Light enough to read on both grounds, simple
  shapes, still. The home page's story card (the name and where it comes
  from, to read, in the one roomy card; the way in follows it without a
  card) ends on a wall of containers:
  `homeHarbor` in `internal/ui/pages/marketing_harbor.templ`: 20-foot
  containers from the side, staggered, only your-app and two others pulled
  out, the whole wall resting on the card's bottom edge.
- **The transcript.** Under the headline, in the first screen, the
  landing page shows a real deploy as terminal output (`components.Code`):
  real moin only, no made-up numbers.

Never: an accent color, gradients, glows or blurred blobs, glassmorphism,
emoji, sparkles, rocket icons, three generic icon cards in a row, small
uppercase mono "eyebrow" labels over every section, stretched type, stock
phrases ("supercharge", "unleash", "seamless", "effortless",
"revolutionize", "next-generation"), fake testimonials, made-up numbers.

## Tokens (internal/ui/components/theme/theme.css)

| Token | Use |
| --- | --- |
| `brand` | the ink: primary buttons, active nav, focus, selection. Foreground color, not a hue |
| `live` | online, live, succeeded (`#2f7d4c` / `#63b57f`) |
| `running` | running, deploying (`#a66d1f` / `#d9a441`) |
| `failed` | failed, offline, destructive (`#b83b32` / `#e06c62`) |
| `idle` | new, unknown, neutral (`#8a867c` / `#7a766c`) |
| `terminal`, `terminal-foreground` | log and command blocks, in both themes (`#efece5` in light, `#1b1a18` in dark) |
| neutrals | `background` (`#f6f4ef` / `#141413`), `card` (`#fbfaf6` / `#1c1b19`), `foreground` (`#1c1b18` / `#eae7df`), `muted` (`#ece9e1` / `#262522`), `muted-foreground` (`#6b685f` / `#9a968b`), `border` |

Classes: `moin-display` (Geist 800, tight), `moin-live`, `moin-running`,
`moin-failed`. Numbers `moin-digits`.

**Logo.** The mark and the wordmark. The mark is Sunrise: a disc with the
sun cut out, half up over the waterline (`assets/img/mark.svg`, on a 24
grid). The wordmark is `moin.`, drawn as a shape: lowercase, with a round
full stop, round like the dot on the i (`assets/img/logo.svg`). Together
they are `components.Wordmark` with `Mark`: the mark as high as the i with
its dot, one o-counter before the m. The favicon is the mark drawn again by
hand for 16 and 32 pixels, in ink on nothing. The app icons and the avatar
are the mark in white on the ink. The OG image uses the same shapes. The
files to download, black and white, SVG and PNG, are in `assets/brand`,
made from these two and shown at `/brand` with the colors, the type and
the voice. The story behind the name is Why moin in the FAQ.

## Geometry

One system, in one place: `internal/ui/components` at the root of the
repo, organized into a `theme/` foundation folder (`theme.css`, `theme.js`,
`base.css`, `layout.css`, `fonts/`, `icons/`) plus flat component files side
by side (`*.templ`, `*.css`, `*.js`: `bar.css`, `button.css`, `card.css`,
`code.css`/`code.js`, `compare.css`, `dialog.css`, `docs.css`/`docs.js`,
`field.css`, `kbd.css`, `list.css`, `marketing.css`, `rows.css`,
`sidebar.css`, `status.css`, `table.css`, `tabs.css`, `toc.css`/`toc.js`,
`web.css`). `components.Handler` assembles CSS on the fly at
`css/components.css`, assembles JS at `js/components.js`, and serves
`theme/fonts/` and `theme/icons/` at `fonts/` and `icons/`. Shared templ
components live alongside them (`Bar`, `AppBar`, `Tabs`, `Sidebar`, `Table`,
`Compare`, `TOC`, `Catalog`, `Card`, `Button`, `Kbd`, `DocsLink`, `Code`, `Dialog`,
`Field`). `components.AssetTag()` and `components.AssetURL()` version asset
paths by `build.Version` on releases and by a deterministic `dev-<12hex>`
content hash of the theme and component CSS and JS files on dev builds
(served with `Cache-Control: no-store` so browsers never hold stale dev CSS).
A page gives a component its content, never a height, radius, padding or
color. To change the look, change the component, not a page.

| Part | Value |
| --- | --- |
| Navbar (`bar.css`, `Bar` / `AppBar`) | Flat, sharp-edged, `3.5rem` (`56 px`) high, `1px solid var(--border)` bottom divider, shared across `site/` and `moin web` |
| Buttons (`button.css`, `Button`) | Unified `2.25rem` (`36 px`) height across headers, toolbars, navbar, rows and dialogs; square `2.25rem` for icon buttons; optional `2.5rem` (`40 px`, `Large`) for marketing hero CTAs; `--radius: 0px` |
| Tabs (`tabs.css`, `Tabs`) | Soft `--muted` block tabs everywhere (top navbar and detail sub-tabs, no bottom underline bars): inactive `--muted-foreground`, hover `--hover`, active `--muted` background with `--foreground` ink; constant `font-weight: 500` so switching tabs never shifts layout |
| Sidebar (`sidebar.css`, `Sidebar`) | Shared navigation rail for `site/` docs (sticky desktop rail + mobile drawer) and `moin web` master lists (`Card: true`), with `.moin-sidebar-group`, `.moin-sidebar-link`, and 44 px thumb targets on small screens |
| Catalog (`catalog.css`, `catalog.js`, `Catalog`) | Apps grouped by category with a filter field and category buttons in a `Sidebar`, shared by `/catalog` on `site/` and `moin web`; below `64rem` the categories are one row that scrolls sideways |
| Table (`table.css`, `Table`) | Shared scrollable data table (`.moin-table-wrap` and `.moin-table`) for `moin web` (Backups snapshots) and markdown prose tables, with `1px solid var(--border)` lines and sharp corners |
| Compare (`compare.css`, `Compare`) | Shared comparison matrix with featured column, badges, groups, and mobile card fallback |
| TOC (`toc.css`, `toc.js`, `TOC`) | Sticky right-side "On this page" rail on desktop docs (`>= 76rem`) with scroll-spy highlighting (`aria-current="location"`) in `toc.js`; hidden below `76rem` |
| Keycaps (`kbd.css`, `Kbd`) | Borderless `--muted` chip with `--foreground` ink, `--font-mono`, `0.75rem`, `0.125rem 0.375rem` padding |
| Docs link (`docs.css`, `DocsLink`) | Quiet inline external link with external icon for context-sensitive docs |
| Code (`code.css`, `Code`, `Command`, `Terminal`) | Monospace code blocks, copyable command bars, and terminal transcripts on `--terminal` |
| Dialogs & fields (`dialog.css`, `field.css`, `Dialog`, `Field`) | Modal sheets and `44 px` (`--press`) high inputs, fields, segments, and search controls, `--radius: 0px` |
| Cards (`card.css`, `Card`) | `--radius: 0px` (`--radius-lg`), `24 px` inside, `1px solid var(--border)` |
| Page | `moin-page`: one width, `16 px` gutters on phones, `24 px` from a tablet up |

Overlays (the search palette) float:
one step lighter than what they cover (`--popover`: `#fcfbf8` in light, `#232220`
in dark), a shadow, no border.

What the pointer is on is lit with `--hover`, the foreground at 6 %, and
pressed with `--active`, at 10 %: cards, rows, items, tabs, everywhere. One
value in `theme/theme.css`, so it shows on any surface.

Never a card in a card. Marketing illustrations (terminal, chat, the
product frame) keep their own shapes.

### Pages

Every page of the site is built like the landing page: sections
(`moin-band`), one gap between them, each opening with `BandHead` in the
middle. A page's first section is its head: `BandHead` with `Page`, its
title the page's h1. moin cloud keeps its app frame.

- A section has ONE title and at most ONE short subtitle. No
  sub-subtitles, no titles inside a section. A group inside a section is
  the title of its card or a group line of a table, not a heading.
- At most one link per section: `More`, quiet, under it. Rows and cards
  that are links are content.
- Nothing gets lost to these rules: extra text folds into the content
  (table rows, list items, card lines) or moves to the docs page the one
  link points to.
- Two widths: the page (`moin-page`, lists, tables, cards) and reading
  width (`moin-narrow`, in the middle: articles, docs, legal, changelog).
- A page that sells ends with the landing's own end, `HomeEnd`.
- A comparison is the `Compare` part, the moin column featured, as on the
  landing.

## Navigation

Every page is a full page load; there is no hx-boost and no client router.
A link changes the page. htmx only answers the search palette. Scripts
live in `assets/js/site.js` and listen on `document`; no page script.

## Status

Every status shows as a colored dot or symbol plus a word, everywhere:

| Kind | Symbol | Words |
| --- | --- | --- |
| live | ● | online, live, the live deploy |
| running | ◐ (animated where possible) | running, deploying |
| done | ✓ muted | a deploy that succeeded but is no longer live |
| ok | ✓ | all good, a backup that restored fine |
| warn | ! | needs you, no backup yet |
| failed | ✗ | failed, offline |
| idle | ○ | new, unknown |

## Terminal (moin/internal/ui/terminal)

The TUI and the CLI draw everything from `internal/ui/terminal`, the
terminal's sibling of the site's kit: the status colors as hex, the symbols
above, `terminal.Badge` and `terminal.State`, and one part per job: the
questions (`Picker`, `Input`, `Confirm`), the lines (`Done`, `Failed`,
`Warn`, `Step`, `Hint`, `Note`, `Heading`, `Item`), `Table`, `Row`, `Keys`,
`Spinner` and `Busy`, and `Spread` and `Hang` for a line's layout. The CLI
asks a question inline and shrinks it to one line; the TUI shows the very
same part in a window. The accent is bold text and the brand mark reverse
video. The CLI's grays read on light and dark backgrounds alike; the TUI's
follow its background. Colors only when stdout is a terminal and `NO_COLOR`
is unset; CI logs stay plain text.

CLI output: one line per fact, the result last. `✓` for done, `✗` with the
reason for failures, `→` for steps, logs indented and dimmed, the next command
to run in bold.

## Words

One thing, one word, on every surface and in every layer: the site, the
CLI, the docs, and the code under them. A rename is a clean break, no
alias and no redirect; the release notes say it under Changed.

| Word | Means | Not |
| --- | --- | --- |
| server | a machine you reach with `ssh`; its name is your SSH alias, like `my-server` | node, host, machine (in copy) |
| daemon | the moin process on a server (`moin daemon`): backups, checks, follows, reports | agent, node agent, connector |
| app | what you deploy | project, service (a service is one container of an app's compose file) |
| deploy | one version of an app, v12; also the verb | release (in copy), build, rollout |
| domain | a name the app answers on, the instant address included | address, route, routing (in copy) |
| backup | an app's database saved in your bucket, on a schedule | copy, snapshot, dump, history, point in time |
| restore | going back to a backup; it can be undone as long as the backups are kept | rollback (that is for deploys), recover |
| check | only the daily test that the newest backup restores | drill, verification, restore check |
| bucket | the S3-compatible bucket you bring, for backups | storage, S3 (alone), object storage (in copy) |
| moin cloud | what moin runs for you: it receives the reports of the daemons, alerts when a server goes silent, and keeps the write-only backup | watcher, monitor, dashboard, hub, hosted hub, control plane, SaaS |
| catalog | the open source apps you deploy with one command; its items are apps | apps (for the place), templates, marketplace |
| changelog | what changed in each version of moin | what's new, release notes |

Examples everywhere: the server `my-server` (two: `staging` and
`production`), the app `my-app` (a second one `blog`), the domain
`my-app.example.com`.

## Copy

Short, concrete, active. Say what happens: "Deploy v4 of blog is live", not
"Your deployment has been successfully completed". Show the command people
type next.

Titles and subtitles carry no commas. Short sentences with full stops:
"Deploy anything. Lose nothing." A section has one title and at most one
short subtitle.

Who speaks:

- The story on the home page: Axel, as "I".
- Site, docs and guides: the product and the reader. "moin does …", "your server". No "I", no "we".
- "We" only where the company promises or answers for something: moin cloud, privacy, terms, prices, "we can't read your backups".
