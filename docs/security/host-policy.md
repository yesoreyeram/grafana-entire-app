# Host policy (SEC-FR-01, SEC-FR-02)

Manifests let users make the Grafana server send HTTP requests. The host policy decides which
targets those requests may reach. Only Grafana **server admins** set it, in `grafana.ini` (or the
matching environment variables); org admins and editors can't change it from the UI.

```ini
[plugin.yesoreyeram-entire-datasource]
; Only these targets may be called. Empty: any target that isn't denied.
; Hostnames, subdomain wildcards (*.example.com matches a.example.com, not example.com),
; IP addresses and CIDR ranges. CIDR and IP entries match the resolved address.
allowed_hosts = api.example.com, *.example.org, 10.20.0.0/16
; Never called, whatever else allows them. Same syntax.
denied_hosts = vault.example.org, 10.0.0.0/8
; CIDR ranges exempt from the built-in deny list, e.g. an upstream on the Grafana host in development.
allowed_internal_networks = 127.0.0.1/32
; Let connections send plain http requests. Default false: https only.
allow_http = false
```

Grafana passes each key to the plugin process as `GF_PLUGIN_<KEY>` (`GF_PLUGIN_ALLOWED_HOSTS`, ...).
Lists are separated by commas or whitespace. Restart Grafana after changing them.

## https only (SEC-FR-02)

Connections send `https` requests only, so credentials and query results always travel over TLS.
Plain `http` is refused, on the first request and on every redirect (an `https` upstream can't
downgrade to `http`), unless a server admin sets `allow_http = true` (`GF_PLUGIN_ALLOW_HTTP`), for
example for an internal API without TLS or a development upstream. Values are `true`/`false` (also
`1`/`0`); anything else is an invalid policy and fails closed. Other schemes are never sent.

## Built-in deny list

Always refused unless `allowed_internal_networks` covers the address: unspecified (`0.0.0.0/8`,
`::`), loopback (`127.0.0.0/8`, `::1`), link-local (`169.254.0.0/16`, `fe80::/10`, which includes
the `169.254.169.254` metadata service of AWS, GCP, Azure and others), cloud metadata
(`100.100.100.200`, `fd00:ec2::254`, `metadata.google.internal`, `metadata.goog`), multicast and
broadcast. IPv4-mapped (`::ffff:127.0.0.1`) and NAT64 (`64:ff9b::7f00:1`) forms are unwrapped
first. Private ranges (`10/8`, `172.16/12`, `192.168/16`) are allowed by default because
self-hosted APIs live there; deny them with `denied_hosts` if connections must stay public.

## Precedence

1. `denied_hosts` wins over everything.
2. The built-in deny list applies unless `allowed_internal_networks` exempts the address.
3. If `allowed_hosts` is set, the target must match it by name or by resolved address.

## Enforcement

- **Before sending** each request (and each redirect, which is a new request) the hostname and
  then the scheme are checked; IP literals are checked as addresses.
- **When dialing**, the plugin resolves the name itself and connects only to addresses the policy
  allows. The checked address is the address connected to, so a DNS answer that changes between
  check and connect (DNS rebinding) can't get through.
- A refused request fails with HTTP 403 and `upstream request failed: host policy`. The host can come
  from an upstream's redirect, so only the plugin's log names it, with the rule
  ([inspect access](inspect-access.md#error-messages)). SQL connections still name the host and the rule.
- An invalid policy fails closed: every connection reports the config error and sends nothing.

## Monitoring refusals (SEC-FR-08)

Every refusal, from a query, a Save & test, a redirect hop or a database dial, writes one `warn`
line `Host policy refused a request` with `datasourceUid`, `connector` (`http` or `sql`), `host`
(as the request or the settings gave it, never the address it resolved to) and `rule`, and counts
`entire_host_policy_refusals_total{rule,connector}`. The rules are:

| Rule               | Refused because                                                              |
| ------------------ | ---------------------------------------------------------------------------- |
| `denied_host`      | the target is in `denied_hosts` or is a cloud metadata hostname              |
| `not_allowed`      | `allowed_hosts` is set and the target matches neither its names nor networks |
| `internal_address` | the target resolves to a built-in denied address                             |
| `scheme`           | the scheme is not `https`, or is `http` while `allow_http` is off            |

Hosts are not metric labels, so series stay bounded; find the host and the connection in the log
line. A database driver may dial again after a refusal, and each refused dial is reported. A rising
`internal_address` or `denied_host` count is worth an alert: someone is probing internal targets.

## Proxies

- `HTTP_PROXY`/`HTTPS_PROXY` set on the Grafana server: the plugin connects to the proxy the
  transport picks even on loopback (it is the server admin's choice). The proxy resolves the
  target, so only the hostname check applies to proxied requests; enforce address rules on the
  proxy as well.
- Grafana's secure socks proxy: the SDK replaces the dialer, so again only the hostname check
  applies.

The scheme rule applies with and without a proxy.
