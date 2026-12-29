#!/usr/bin/env python3
"""Build the PR description with every screenshot in docs/screenshots.

Usage: python3 scripts/pr_body.py <git-sha> > /tmp/pr-body.md

Images are linked by commit SHA so each push shows the screenshots taken for it,
not a cached copy from an earlier push.
"""
import pathlib
import sys

REPO = "yesoreyeram/grafana-entire-app"
ROOT = pathlib.Path(__file__).resolve().parent.parent

SUMMARY = """\
Composable datasources MVP: an **Entire** app plugin with a nested backend datasource.
Users describe a JSON HTTP API in a **manifest**, publish it to an org-wide registry, and
create any number of **connections** (datasources) from it. Queries run in the Go backend,
so panels, alerts and recorded queries all work.

### What's in it
- **Manifests** page: searchable grid; editor with Definition, Preview, Test, Connections, History.
- **Live manifests**: connections follow the published manifest by name. Edits are drafts that
  can be tested before publishing; publish flags breaking and security-relevant changes and asks to confirm.
- **URL modes**: `input` (connection enters URL), `static` (fixed SaaS URL), `template`
  (connection fills parts such as a subdomain).
- **Auth**: none, basic, bearer, API key (header or query). Secrets live in `secureJsonData`
  and are redacted in the query inspector.
- **Connections** page: all connections with manifest filter, configure and Explore links.

Requirements are in `docs/requirements/`; remaining work is tracked as epics in issues.

> Changes to either `plugin.json` need a Grafana server restart.
"""


def title(name: str) -> str:
    return name.split("-", 1)[1].replace("-", " ").capitalize()


def main() -> None:
    sha = sys.argv[1] if len(sys.argv) > 1 else "mvp"
    shots = sorted((ROOT / "docs" / "screenshots").glob("*.png"))
    lines = [SUMMARY, f"### Screenshots (`{sha[:7]}`)", ""]
    for shot in shots:
        url = f"https://github.com/{REPO}/blob/{sha}/docs/screenshots/{shot.name}?raw=true"
        lines += [f"**{title(shot.stem)}**", "", f"![{shot.stem}]({url})", ""]
    print("\n".join(lines))


if __name__ == "__main__":
    main()
