# Changelog

## 1.0.0 (Unreleased)

Initial release.

### Security

- Queries no longer return the upstream's response headers or body, for any user. Before, anyone who
  could query a connection could read them by setting `inspect` on a query. They will come only from the
  manifest **Test** tab, to users who can edit manifests, and stay hidden for everyone until it is
  verified that Grafana never caches them (RFC 0014, SEC-INSP-11). A query that still sets `inspect`
  runs as before and gets an info notice.
- **Grafana Enterprise with query caching:** if caching was on for an Entire connection, clean the
  query cache once after upgrading. Answers cached by an earlier build can still hold response details
  until they expire.
