# Changelog

## 1.0.0 (Unreleased)

Initial release.

### Security

- A manifest can't set the `Authorization` header in a request when its `auth.types` can set it too
  (`basic`, `bearer`, or an API key header of that name): one silently replaced the other. Publishing
  such a manifest is refused, and a published one fails with `authorization_conflict` on connections
  where both apply (RFC 0009, AUTH-BIND-12).
- Queries no longer return the upstream's response headers or body, for any user. Before, anyone who
  could query a connection could read them by setting `inspect` on a query. They will come only from the
  manifest **Test** tab, to users who can edit manifests, and stay hidden for everyone until it is
  verified that Grafana never caches them (RFC 0014, SEC-INSP-11). A query that still sets `inspect`
  runs as before and gets an info notice.
- Error messages of http queries and **Save & test** no longer quote what the upstream sent, for any
  user: they give the status, content type, size and a well-known error code, or the kind of failure
  (RFC 0014, SEC-INSP-10). **Alert templates or log queries that match the old text need updating.**
- The response details of the **Test** tab mask credentials the upstream issued, not only the ones Entire
  sent: a few headers show a value, others only their name or a count, and values under names like
  `access_token` or `password` read `***`, also inside JSON strings, URLs and form bodies (RFC 0014,
  SEC-INSP-04, SEC-INSP-05).
- Requests that carry a credential no longer follow redirects, on the same host either; they fail with
  `redirect refused` (RFC 0009, AUTH-SEC-08). **If an API redirects, for example to add a trailing slash
  or for a renamed resource, change the connection's URL or the manifest's path to the final address.**
- A secret made only of digits no longer reaches panels when an API or a database returns it as a number:
  every number that equals or contains it is null, and the panel shows a warning (AUTH-NFR-08). **On a
  connection with a short numeric secret this can hide ordinary numbers too; use a longer secret or one
  with letters.**
- Secrets are redacted however an upstream percent-encodes them. Before, only the encodings Entire itself
  writes were found, so `abc/def` echoed as `abc%2fdef`, `ab%63%2Fdef` or, in a URL inside a URL,
  `abc%252Fdef` was shown in panels and response details (RFC 0008, AUTH-SEC-03).
- **Grafana Enterprise with query caching:** if caching was on for an Entire connection, clean the
  query cache once after upgrading. Answers cached by an earlier build can still hold response details
  until they expire.
