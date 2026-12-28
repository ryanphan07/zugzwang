# Pending notes: z4-s10-example-page (stacked on #75)

## Decisions (no numbers yet)

### 2026-12-28 — The example page has its own template
Decision: /example is public, built once at start from an invented session and invented profile cells, through `coach.Summarize` and `section.fill`, with its own template. A test keeps the sentences it shares with the session and profile pages equal.
Alternative: reuse profile.html and session.html with conditions around their buttons.
Why: the two signed-in pages and `render` stay untouched.
Tradeoff: repeated markup; a new sentence on a signed-in page does not reach the example by itself.

### 2026-12-28 — The site allows its own images, and pages carry link-preview tags
Decision: the content policy adds `img-src 'self'` for the tab icon. Every page has the same description and preview picture; the picture's full address comes from a `baseURL` template function set in `New`.
Alternative: no icon; a per-page description.
Why: a shared link needs a full picture address, and no tag may hold anything about a player.
Tradeoff: the preview picture is a fixed screenshot of /example and goes stale if that page changes.

### 2026-12-28 — Month cells of the findings are marked so they do not wrap
Decision: `findingsHTML` wraps a table cell that holds only YYYY-MM in a `nowrap` span.
Alternative: CSS alone, which cannot select a cell by its content and would have to stop whole columns of words from wrapping; a change to internal/markdown.
Why: a browser breaks "2026-10" after the hyphen on a phone.
Tradeoff: one more pass over the converted HTML.

## Status
- Done: internal/web/example.go, templates/example.html, static/favicon.svg, static/preview.png, the route, the home page and README links, preview tags, the findings month cells.
- Deviations from brief: existing tests changed because the brief's own changes broke them: the expected policy header (home, public and session tests); the home page test's ban on full addresses now skips the one og:image tag; the profile test registers `baseURL` to parse the layout. The findings cells are data cells, not row headings. The fix is in findings.go as well as style.css.
- Checks: `make check` exit 0.
- Not verified: the live address, a phone, and how a chat app shows the preview.
- Open: none.

## Resume log
## 2026-12-28 — z4-s10-example-page
**Built:** a public /example page showing an invented player's session and profile, and link-preview tags with a picture on every page.
**How:** Go templates, `coach.Summarize` and `section.fill` on fixed inputs, a `baseURL` template function, `img-src 'self'` in the content policy.
**Measured:** none
**Unverified:** the live page on a phone and the preview in a chat app.
