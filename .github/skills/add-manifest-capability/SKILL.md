---
name: add-manifest-capability
description: Add or change a manifest format feature (field, template syntax, URL mode, auth type, frame mapping) consistently across Go runtime, TypeScript types, editors, samples and docs.
---

# Add a manifest capability

A manifest feature touches both runtimes and the UI. Change all of these together:

1. **Requirements:** add or update the ID in `docs/requirements/manifest.md` (and `http-connector.md`/`auth-and-secrets.md` if relevant).
2. **Go:** types and validation in `pkg/manifest/manifest.go`; runtime behaviour in `pkg/plugin/runtime.go`; secrets via `PluginSettings` and `redact`.
3. **TypeScript:** types and `parseManifest` in `src/shared/manifest.ts`; breaking-change rules in `compareManifests`.
4. **UI:** config editor (`src/datasource/components/ConfigEditor.tsx`), query editor (`QueryEditor.tsx`), manifest Preview and Definition cheat sheet (`src/pages/manifest/`).
5. **Samples:** update `src/samples/*.manifest.json`, then `mise run provisioning`.
6. **Tests:** Go table tests, Jest tests for parse/compare, and an e2e check if the UI changed. Keep Go and TS validation behaviour identical.
7. **Docs:** README manifest reference.
8. Backwards compatibility: existing registries and connections must keep working; add a migration in `normalize` (TS) and the registry reader (Go) if stored shapes change.
