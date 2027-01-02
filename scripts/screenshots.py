"""Captures screenshots of the app and connection pages from a running Grafana.

Usage: python3 scripts/screenshots.py [grafana-url]   (default http://localhost:3000, admin/admin)
Writes PNGs to docs/screenshots/. Expects the dev provisioning (npm run provisioning) to be loaded.
"""

import base64
import contextlib
import json
import os
import shutil
import sys
import urllib.error
import urllib.request

from playwright.sync_api import sync_playwright

BASE = sys.argv[1] if len(sys.argv) > 1 else "http://localhost:3000"
APP = "/a/yesoreyeram-entire-app"
OUT = os.path.join(os.path.dirname(__file__), "..", "docs", "screenshots")


def api(method, path, body=None):
    """Calls the Grafana API as admin (used to stage a draft for the breaking-change screenshots)."""
    req = urllib.request.Request(f"{BASE}{path}", method=method, data=json.dumps(body).encode() if body else None)
    req.add_header("Authorization", "Basic " + base64.b64encode(b"admin:admin").decode())
    req.add_header("Content-Type", "application/json")
    with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(req) as r:
        return json.loads(r.read() or b"null")


def set_draft(name, manifest):
    s = api("GET", "/api/plugins/yesoreyeram-entire-app/settings")
    reg = s["jsonData"]["registry"]
    if manifest is None:
        reg["manifests"][name].pop("draft", None)
    else:
        reg["manifests"][name]["draft"] = {"manifest": manifest, "updatedAt": "2026-12-17T10:00:00Z", "updatedBy": "admin"}
    api("POST", "/api/plugins/yesoreyeram-entire-app/settings", {"enabled": True, "pinned": s.get("pinned", False), "jsonData": s["jsonData"]})


def ensure_datasource(uid, name, json_data):
    """Creates a connection that isn't in the dev provisioning (left in place if it already exists)."""
    try:
        api("GET", f"/api/datasources/uid/{uid}")
    except urllib.error.HTTPError as e:
        if e.code != 404:
            raise
        api("POST", "/api/datasources", {"uid": uid, "name": name, "type": "yesoreyeram-entire-datasource", "access": "proxy", "jsonData": json_data})


def delete_datasource(uid):
    try:
        api("DELETE", f"/api/datasources/uid/{uid}")
    except urllib.error.HTTPError as e:
        if e.code != 404:
            raise


def publish(name, manifest, etag):
    """Publishes through the app backend, as the editor does; returns the entry's new tag."""
    registry = api("POST", f"/api/plugins/yesoreyeram-entire-app/resources/manifests/{name}/publish", {"etag": etag, "manifest": manifest})
    return registry["manifests"][name]["etag"]


def history_example():
    """Publishes two revisions of a throwaway manifest, so History shows recorded change summaries (AUD-FR-01)."""
    first = {
        "schemaVersion": 1, "kind": "http", "description": "Orders of the shop",
        "url": {"type": "static", "value": "https://shop.example.com/v1"},
        "auth": {"types": ["bearer"]},
        "queries": [
            {"id": "orders", "params": [{"key": "status"}], "request": {"path": "/todos", "query": {"status": "${status}"}},
             "frame": {"fields": [{"name": "id", "path": "$.id", "type": "number"}, {"name": "title", "path": "$.title"}]}},
            {"id": "legacy", "request": {"path": "/posts"}},
        ],
    }
    second = json.loads(json.dumps(first))
    second["description"] = "Orders and customers of the shop"
    second["url"]["value"] = "https://shop.example.com/v2"
    second["queries"] = [second["queries"][0], {"id": "customers", "request": {"path": "/users"}}]
    second["queries"][0]["frame"]["fields"][0]["type"] = "string"
    second["queries"][0]["params"].append({"key": "limit", "type": "number"})
    return first, second


@contextlib.contextmanager
def sql_manifest(name):
    """Publishes a sql manifest through the app's registry API for the duration of a screenshot."""
    writes = f"/api/plugins/yesoreyeram-entire-app/resources/manifests/{name}"
    manifest = {
        "schemaVersion": 1,
        "kind": "sql",
        "driver": "postgres",
        "name": name,
        "description": "Orders in the shop database",
        "queries": [{"id": "daily", "sql": "SELECT $__timeGroup(created_at, 1d) AS time, count(*) FROM orders WHERE $__timeFilter(created_at) GROUP BY 1"}],
    }
    registry = api("POST", f"{writes}/publish", {"etag": None, "manifest": manifest})
    try:
        yield name
    finally:
        api("POST", f"{writes}/delete", {"etag": registry["manifests"][name]["etag"], "force": True})


VIEWER = {"login": "screenshot-viewer", "password": "screenshot-viewer-pw"}


def ensure_viewer():
    """Creates a Viewer (no plugins:write, no datasources:create) for the read-only screenshots."""
    try:
        api("POST", "/api/admin/users", {"name": "Viewer", **VIEWER})
    except urllib.error.HTTPError as e:
        if e.code != 412:  # already exists
            raise


def log_in(page, user, password):
    page.goto(f"{BASE}/login")
    page.get_by_label("Email or username").fill(user)
    page.get_by_label("Password").first.fill(password)
    page.get_by_role("button", name="Log in").click()
    page.wait_for_timeout(1500)
    skip = page.get_by_role("button", name="Skip")
    if skip.count():
        skip.click()
    page.wait_for_load_state("networkidle")


def chrome():
    for p in ("google-chrome", "chromium", "chromium-browser"):
        if shutil.which(p):
            return shutil.which(p)
    return None


def settle(page, text=None):
    page.wait_for_load_state("networkidle")
    if text:
        page.get_by_text(text, exact=False).first.wait_for(timeout=20000)
    page.wait_for_timeout(1200)


def shot(page, name, full=True):
    path = os.path.join(OUT, f"{name}.png")
    page.screenshot(path=path, full_page=full)
    print("wrote", path)


def main():
    os.makedirs(OUT, exist_ok=True)
    with sync_playwright() as p:
        exe = chrome()
        browser = p.chromium.launch(executable_path=exe) if exe else p.chromium.launch()
        page = browser.new_page(viewport={"width": 1600, "height": 1000}, device_scale_factor=1)

        log_in(page, "admin", "admin")

        # Manifests
        page.goto(f"{BASE}{APP}/manifests")
        settle(page, "httpbin")
        shot(page, "01-manifests")

        page.goto(f"{BASE}{APP}/manifests/httpbin")
        settle(page, "Valid manifest")
        shot(page, "02-manifest-definition")

        page.get_by_role("tab", name="Preview").click()
        settle(page, "Connection settings")
        shot(page, "03-manifest-preview")

        page.goto(f"{BASE}{APP}/manifests/jsonplaceholder")
        settle(page, "Valid manifest")
        page.get_by_role("tab", name="Test").click()
        settle(page, "Run against")
        page.get_by_role("button", name="Run").click()
        request = page.get_by_test_id("test-request")
        request.wait_for(timeout=30000)
        page.wait_for_timeout(800)
        shot(page, "04-manifest-test")

        request.get_by_text("Request details").click()
        page.wait_for_timeout(500)
        shot(page, "21-manifest-test-request")

        page.get_by_role("tab", name="Connections").click()
        settle(page, "Configure")
        shot(page, "05-manifest-connections")

        page.get_by_role("tab", name="History").click()
        settle(page, "rev 1")
        shot(page, "06-manifest-history")

        # What each published revision changed (AUD-FR-01), on a throwaway manifest.
        first, second = history_example()
        left_over = api("GET", "/api/plugins/yesoreyeram-entire-app/settings")["jsonData"]["registry"]["manifests"].get("shop-orders")
        if left_over:  # from an interrupted earlier run
            api("POST", "/api/plugins/yesoreyeram-entire-app/resources/manifests/shop-orders/delete", {"etag": left_over["etag"]})
        tag = publish("shop-orders", second, publish("shop-orders", first, None))
        page.goto(f"{BASE}{APP}/manifests/shop-orders")
        settle(page, "Valid manifest")
        page.get_by_role("tab", name="History").click()
        settle(page, "First publish")
        shot(page, "29-manifest-history-changes")
        api("POST", "/api/plugins/yesoreyeram-entire-app/resources/manifests/shop-orders/delete", {"etag": tag})
        page.goto(f"{BASE}{APP}/manifests/jsonplaceholder")
        settle(page, "Valid manifest")
        page.get_by_role("tab", name="History").click()
        settle(page, "rev 1")

        # Deleting a manifest that connections use (REG-FR-06)
        page.get_by_role("button", name="Delete manifest").click()
        settle(page, "Type the manifest name to confirm")
        shot(page, "20-delete-manifest-in-use", full=False)
        page.get_by_role("button", name="Cancel").click()

        # Publish review (REG-FR-04, AUTH-UI-02): a saved draft that drops queries and sends a secret in the URL, then Publish
        set_draft("jsonplaceholder", {
            "name": "jsonplaceholder",
            "description": "Users only",
            "url": {"type": "input"},
            "connection": {"fields": [{"key": "token", "label": "Access token", "type": "secret", "placement": {"query": ["access_token"]}}]},
            "queries": [{"id": "users", "label": "Users", "request": {"path": "/users"}}],
        })
        page.goto(f"{BASE}{APP}/manifests/jsonplaceholder")
        settle(page, "Breaking for existing connections")
        shot(page, "07-manifest-breaking-changes")
        page.get_by_role("button", name="Publish", exact=True).click()
        settle(page, "Publish breaking or security-relevant changes?")
        shot(page, "08-publish-confirm", full=False)
        page.get_by_role("button", name="Cancel").click()
        set_draft("jsonplaceholder", None)

        page.goto(f"{BASE}{APP}/manifests/new")
        settle(page, "Connections refer to the manifest by this name")
        page.get_by_placeholder("my-api").fill("billing-api")
        settle(page)
        shot(page, "09-new-manifest")

        # Leaving the editor with unsaved changes asks first (UI-FR-10)
        page.get_by_role("link", name="Manifests", exact=True).last.click()
        settle(page, "Unsaved changes")
        shot(page, "16-unsaved-changes", full=False)
        page.get_by_role("button", name="Discard changes").click()
        settle(page)

        # The definition editor completes properties from the manifest schema (MAN-FR-10)
        page.goto(f"{BASE}{APP}/manifests/new")
        settle(page, "Connections refer to the manifest by this name")
        page.locator(".monaco-editor").first.click()
        page.keyboard.press("ControlOrMeta+A")
        page.keyboard.press("Delete")
        page.keyboard.insert_text(
            # Monaco indents each new line itself, so the text carries no indentation.
            '{\n"schemaVersion": 1,\n"kind": "http",\n"name": "billing-api",\n'
            '"queries": [\n{\n"id": "invoices",\n\n}\n]\n}'
        )
        for _ in range(3):
            page.keyboard.press("ArrowUp")
        page.keyboard.press("End")
        page.keyboard.press("Control+Space")
        page.locator(".monaco-editor .suggest-widget").get_by_text("request", exact=True).wait_for()
        settle(page)
        shot(page, "19-manifest-schema-autocomplete", full=False)
        page.keyboard.press("Escape")
        page.get_by_role("link", name="Manifests", exact=True).last.click()
        settle(page, "Unsaved changes")
        page.get_by_role("button", name="Discard changes").click()
        settle(page)

        # Connections
        page.goto(f"{BASE}{APP}/connections")
        settle(page, "httpbin (basic auth)")
        shot(page, "10-connections")

        # Connection settings for each URL type
        ensure_datasource("grafana-play", "Grafana Play (template URL)", {"manifest": "grafana-stack", "authType": "bearer", "config": {"stack": "play"}})
        for uid, name in (("httpbin-bearer", "11-connection-static-url"), ("grafana-play", "12-connection-template-url"), ("jsonplaceholder", "13-connection-input-url")):
            page.goto(f"{BASE}/connections/datasources/edit/{uid}")
            settle(page, "Follows manifest")
            shot(page, name)

        # A new connection with a required field still empty (MAN-FR-03)
        ensure_datasource("required-demo", "Grafana stack (incomplete)", {"manifest": "grafana-stack", "authType": "bearer"})
        page.goto(f"{BASE}/connections/datasources/edit/required-demo")
        settle(page, "Stack slug is required")
        shot(page, "15-connection-required-field")
        delete_datasource("required-demo")

        # A sql connection: database server, credentials and TLS (SQL-FR-02)
        with sql_manifest("orders-db") as manifest_name:
            ensure_datasource("orders-db", "Orders database", {"manifest": manifest_name, "host": "db.internal", "database": "orders", "username": "grafana_reader"})
            page.goto(f"{BASE}/connections/datasources/edit/orders-db")
            settle(page, "Database server")
            shot(page, "27-connection-sql")
            delete_datasource("orders-db")

        # Query builder in Explore
        page.goto(f"{BASE}/explore?schemaVersion=1&orgId=1")
        settle(page)
        page.goto(
            f"{BASE}/explore?orgId=1&left="
            + '%7B%22datasource%22:%22jsonplaceholder%22,%22queries%22:%5B%7B%22refId%22:%22A%22,%22datasource%22:%7B%22uid%22:%22jsonplaceholder%22%7D,'
            + '%22queryId%22:%22todos%22,%22params%22:%7B%22userId%22:%5B%221%22,%222%22%5D,%22completed%22:%22true%22%7D%7D%5D,%22range%22:%7B%22from%22:%22now-1h%22,%22to%22:%22now%22%7D%7D'
        )
        settle(page, "User IDs")
        page.wait_for_timeout(2500)
        shot(page, "14-explore-query-builder", full=False)

        # Read-only pages for users without write permission (UI-FR-11)
        ensure_viewer()
        viewer = browser.new_page(viewport={"width": 1600, "height": 1000}, device_scale_factor=1)
        log_in(viewer, VIEWER["login"], VIEWER["password"])
        viewer.goto(f"{BASE}{APP}/manifests")
        settle(viewer, "Read-only access")
        shot(viewer, "17-read-only-manifests")
        viewer.goto(f"{BASE}{APP}/manifests/jsonplaceholder")
        settle(viewer, "Valid manifest")
        shot(viewer, "18-read-only-manifest-editor")

        light_theme_at_min_width(browser)

        browser.close()


def light_theme_at_min_width(browser):
    """The main pages in the light theme at the narrowest supported width, 1280 px (UI-NFR-02)."""
    api("PUT", "/api/user/preferences", {"theme": "light"})
    try:
        # Tall enough for the longest page, so the captures need no full-page stitching.
        page = browser.new_page(viewport={"width": 1280, "height": 1400}, device_scale_factor=1)
        log_in(page, "admin", "admin")

        page.goto(f"{BASE}{APP}/manifests")
        settle(page, "httpbin")
        shot(page, "22-light-manifests", full=False)

        page.goto(f"{BASE}{APP}/manifests/jsonplaceholder")
        settle(page, "Valid manifest")
        shot(page, "23-light-manifest-definition", full=False)

        page.get_by_role("tab", name="Test").click()
        settle(page, "Run against")
        page.get_by_role("button", name="Run").click()
        page.get_by_test_id("test-request").wait_for(timeout=30000)
        page.wait_for_timeout(800)
        shot(page, "24-light-manifest-test", full=False)

        page.goto(f"{BASE}{APP}/connections")
        settle(page, "httpbin (basic auth)")
        shot(page, "25-light-connections", full=False)

        page.goto(f"{BASE}/connections/datasources/edit/httpbin-basic")
        settle(page, "Follows manifest")
        shot(page, "26-light-connection-settings", full=False)
    finally:
        api("PUT", "/api/user/preferences", {"theme": ""})


if __name__ == "__main__":
    main()
