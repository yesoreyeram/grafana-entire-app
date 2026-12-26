---
name: refresh-screenshots
description: Regenerate docs/screenshots for every app page and update the PR description with them. Use after any UI change in grafana-entire-app.
---

# Refresh screenshots and the PR description

1. `mise run grafana` (local Grafana with the plugin and provisioning).
2. Python Playwright: `pip install playwright` and either `python3 -m playwright install chromium` or rely on system Chrome at `/usr/bin/google-chrome`.
3. `mise run screenshots` → writes `docs/screenshots/NN-name.png`. Add new pages to `scripts/screenshots.py` with the next number.
4. Open each changed image and check: no error banners, no clipped text, realistic data, dark theme consistent.
5. Commit the images, push, then update the PR:
   ```bash
   python3 scripts/pr_body.py "$(git rev-parse HEAD)" > /tmp/body.md
   gh api -X PATCH repos/yesoreyeram/grafana-entire-app/pulls/<number> -F body=@/tmp/body.md
   ```
   Use the REST API (`gh api`); GraphQL may be unavailable.
6. `mise run grafana:stop`.
