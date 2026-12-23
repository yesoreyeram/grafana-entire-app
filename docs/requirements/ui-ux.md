# App UI and UX

The app must look and behave like the rest of Grafana: `@grafana/ui` components, theme tokens,
`PluginPage` layout, and Grafana's patterns for lists, empty states and confirmations.

## Functional requirements

| ID       | Requirement                                                                                                                                                                                                                                           | Priority | Status     |
| -------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | ---------- |
| UI-FR-01 | Sidebar nav with **Manifests** and **Connections**.                                                                                                                                                                                                   | P0       | Done       |
| UI-FR-02 | Manifests: searchable grid with status, URL mode, auth and counts; empty state with **Add samples** and **New manifest**.                                                                                                                             | P0       | Done       |
| UI-FR-03 | Manifest editor tabs: Definition, Preview, Test, Connections, History.                                                                                                                                                                                | P0       | Done       |
| UI-FR-04 | Definition: code editor with schema autocomplete and inline errors (MAN-FR-10).                                                                                                                                                                       | P0       | Done       |
| UI-FR-05 | A form-based editor for common cases (URL, auth, fields, queries) that stays in sync with the JSON.                                                                                                                                                   | P1       | Todo       |
| UI-FR-06 | Test: run any query against any connection using the draft, showing table, request (redacted) and timing.                                                                                                                                             | P0       | Done (#31) |
| UI-FR-07 | Connections page: search, manifest filter, configure, Explore, create.                                                                                                                                                                                | P0       | Done       |
| UI-FR-08 | Config editor shows only what the manifest needs (URL by mode, allowed auth, declared fields).                                                                                                                                                        | P0       | Done       |
| UI-FR-09 | Query editor generated from params, supports dashboard variables, validates required params.                                                                                                                                                          | P0       | Done (#33) |
| UI-FR-10 | Unsaved-changes prompt when leaving the editor.                                                                                                                                                                                                       | P0       | Done       |
| UI-FR-11 | Users without write permission see read-only pages with no write actions.                                                                                                                                                                             | P0       | Done       |
| UI-FR-12 | Write actions are gated on the scoped permission (`plugins:write` on `plugins:id:yesoreyeram-entire-app`), not the action alone, so a user who can write another plugin's settings stays read-only here.                                              | P1       | Todo       |
| UI-FR-13 | Test: show the raw upstream response (status, headers, start of the body; secrets redacted) next to the table, so a frame mapping can be debugged against what the API returned.                                                                      | P1       | Done (#53) |
| UI-FR-14 | sql manifests and connections read as databases: the manifest grid shows the driver instead of the URL mode and auth types, and the connections list shows `host:port/database` and the database user instead of a URL and auth type.                 | P1       | Done (#45) |
| UI-FR-15 | Array params keep values that contain commas: dashboard variables are collected with a formatter, not split on commas.                                                                                                                                | P1       | Done (#64) |
| UI-FR-17 | The manifest editor never saves the wrong definition: each manifest has its own editor state, nothing can be edited until the registry has loaded, a failed connections listing doesn't discard it, and edits can't be lost while a write is pending. | P0       | Done (#96) |

## Non-functional requirements

| ID        | Requirement                                                                                                                                                | Priority | Status               |
| --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------- | -------- | -------------------- |
| UI-NFR-01 | Use `@grafana/ui` first; custom components only where none exists, styled with theme tokens via `useStyles2`.                                              | P0       | Done                 |
| UI-NFR-02 | Works in light and dark themes and at 1280 px width and up without horizontal scroll.                                                                      | P0       | Done (#35)           |
| UI-NFR-03 | Accessible: labelled inputs, keyboard navigation, focus states; no axe violations of serious level.                                                        | P1       | Todo                 |
| UI-NFR-04 | All pages have `data-testid` hooks from a central selectors file for e2e tests.                                                                            | P1       | Todo                 |
| UI-NFR-05 | Screenshots of every page are regenerated with `scripts/screenshots.py` and shown in the PR.                                                               | P0       | Done                 |
| UI-NFR-06 | No deprecated `@grafana/ui` components: `Select`/`MultiSelect` are replaced by `Combobox`/`MultiCombobox`, and ESLint reports no `no-deprecated` warnings. | P1       | Done (#33, #53, #55) |
| UI-NFR-07 | Long values (connection and manifest names, URLs) wrap or truncate with the full value on hover, so data can't push a page or table wider than 1280 px.    | P1       | Todo                 |
