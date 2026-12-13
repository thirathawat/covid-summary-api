# COVID-19 Summary API

[![Verify][ci-badge]][ci]

`GET /covid/summary` returns case counts by province and age group. Each
request reads the configured JSON feed. The default feed is a static sample.
Its counts describe that dataset and do not indicate current infection rates.

[OpenAPI specification](openapi.yaml) · [Docker](#run-the-container) ·
[Contributing](CONTRIBUTING.md) · [Security policy](SECURITY.md)

## Run locally

Use Git and Go 1.27.5 or a compatible newer toolchain. Clone the repository
and start the Gin server on the loopback interface.

```sh
git clone https://github.com/thirathawat/covid-summary-api.git
cd covid-summary-api
HOST=127.0.0.1 go run -tags=nomsgpack .
```

In another terminal, check that the process responds, then request a summary.
The first command should print `OK`. The second needs access to the feed.

```sh
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/covid/summary
```

Stop the server with Ctrl+C. If port 8080 is busy, set `PORT=9090` on the
server command and use the same port in both URLs.

## HTTP contract

All three routes support `GET` and
[`HEAD`](https://www.rfc-editor.org/rfc/rfc9110.html#section-9.3.2).
A summary `HEAD` still fetches the feed. Use `/healthz` for liveness probes.

| Path | Successful GET response |
| --- | --- |
| `/` | `{"message":"COVID API"}` |
| `/healthz` | Plain text `OK`, independent of the feed |
| `/covid/summary` | JSON with `Province` and `AgeGroup` counts |

Paths must match exactly. Unregistered paths, including a trailing slash on
`/healthz` or `/covid/summary`, return `404`. Unsupported methods on a
registered path return `405` with `Allow: GET, HEAD`. Responses include
[`Cache-Control: no-store`](https://www.rfc-editor.org/rfc/rfc9111.html#section-5.2.2.5).

### Conditional requests

The service does not issue entity tags (ETags). For an otherwise successful
`GET` or `HEAD`, only the wildcard matches an existing representation.

| Request header | Result |
| --- | --- |
| `If-Match: *` | The request proceeds. |
| `If-Match: "v1"` | The server returns `412` with no body. |
| `If-None-Match: *` | The server returns `304` with no body. |
| `If-None-Match: "v1"` | The request proceeds. |

The server checks `If-Match` first. Request errors take priority over
[preconditions](https://www.rfc-editor.org/rfc/rfc9110.html#section-13.2).
For example, an unavailable feed still produces `503` for a summary request
with `If-None-Match: *`.

### How cases count

In this example, two of the three records have a known province.

```json
{
  "Data": [
    {"ProvinceId": 1, "Province": "Bangkok", "Age": 30},
    {"ProvinceId": 1, "Province": "Bangkok", "Age": 31},
    {"ProvinceId": null, "Province": null, "Age": null}
  ]
}
```

The resulting summary counts all three ages.

```json
{
  "Province": {"Bangkok": 2},
  "AgeGroup": {"0-30": 1, "31-60": 1, "N/A": 1}
}
```

Each record contributes to one age group. Ages 1 through 30 use `0-30`,
ages 31 through 60 use `31-60`, and higher ages use `61+`. Zero, negative,
missing and null ages use `N/A`.

A province counts when both `ProvinceId` and `Province` are present and
non-null. The last complete record for an ID supplies its display name.
Counts for IDs with the same display name add together. Groups with no cases
are omitted. An empty array produces two empty objects.

### Feed failures

If the feed is unavailable or invalid, the summary endpoint returns `503`.
The GET response includes the JSON `message` value `failed to fetch COVID data`
and a `timestamp` in Unix seconds. The service discards partial counts.
Check the `reason` field in the service logs.

-   For a connection failure, check DNS, certificate trust and network access
    from the runtime. The HTTP client has a 30-second timeout.
-   For an unexpected HTTP status, configure the final URL. The service
    requires `200` and refuses redirects.
-   For invalid data, check for a single
    [UTF-8 JSON document](https://www.rfc-editor.org/rfc/rfc8259.html#section-8.1)
    with a `Data` array of objects. Non-null ages and province IDs must be
    integers. Province names must be strings when present and non-null.
    Names are case sensitive, so `age` cannot override `Age`. Extra fields
    are ignored. The decoder rejects malformed Unicode and
    [duplicate names](https://www.rfc-editor.org/rfc/rfc7493.html#section-2.3).
-   For an oversized feed, check its size after decompression. The service
    accepts up to 4 MiB per response.

## Configuration

Process variables take precedence over an optional `.env` file in the working
directory. Defaults apply only when a setting is absent. Restart the process
after changing the configuration. For local development, copy
[`.env.example`](.env.example) to `.env` and edit the values you need.

| Variable | Default | Meaning |
| --- | --- | --- |
| `HOST` | Empty | All interfaces. Use an unbracketed address for IPv6. |
| `PORT` | `8080` | Decimal TCP port from 1 through 65535. |
| `COVID_URL` | `https://static.wongnai.com/devinterview/covid-cases.json` | Absolute HTTP or HTTPS URL without credentials or a fragment. |

Use a trusted HTTPS source in production. Restrict outbound access to the
intended feed. The service accepts plain HTTP for local fixtures. Encode
spaces in the URL query as `%20`. Invalid
[query syntax](https://www.rfc-editor.org/rfc/rfc3986.html#section-3.4)
prevents startup. The HTTP client preserves the query after configuration
is loaded.

In a local `.env` file, use single quotes to keep literal dollar signs in a
URL. For example, `COVID_URL='http://localhost:9000/cases?key=$ABC'`
preserves `$ABC`. Unquoted and double-quoted values allow variable expansion.

## Run the container

Build the image with Docker and Make. The image includes the executable
and CA certificates and runs as UID 65532.

```sh
make image
docker run --rm --read-only --cap-drop ALL --stop-timeout 45 \
  -p 127.0.0.1:8080:8080 covid-summary-api:local
```

Pass environment variables to Docker with `-e` or `--env-file`. The build
excludes local environment files. If you use the local example file with
Docker, remove the `HOST` line so the container listens on all interfaces.
Restrict access at the published port.

Terminate TLS at the ingress and set access controls and concurrency limits
there. Gin ignores forwarded client IP headers. The service counts cases
as it reads them. Each active summary request still needs an upstream
connection and memory for the decoder and province counts.

The process writes JSON logs to stdout. The `duration` field measures elapsed
time in nanoseconds for HTTP 200 responses and failed feed fetches. If Gin
reports a write error for a JSON or health response, the service logs a
warning. These logs omit query strings and individual records.

On `SIGTERM` or `SIGINT` the server stops accepting connections and allows
up to 40 seconds for active requests to finish. Give the container more
than 40 seconds before forcing termination.

## Verify a change

Run the following checks with Go, Make, a C compiler for the race detector,
and golangci-lint v2.14.0 installed. The tests use local HTTP servers.
The vulnerability scan and tool downloads require network access.

```sh
make verify
make lint
```

`make verify` runs vet, race-enabled tests, module checks, govulncheck,
workflow linting and a build. The contract test uses kin-openapi to validate
the specification and check response schemas. It checks the status, headers
and body for each test case and compares the routes and status codes served
by Gin with those in `openapi.yaml`.

`make lint` checks Go style and formatting. Make and Docker use Gin’s
`nomsgpack` build tag because the service only returns JSON and plain text.
CI builds the image and checks that OpenSSL can read a certificate from its
CA bundle. It verifies the exact `200` and `OK` health response, JSON logs
and a clean shutdown. The smoke test runs without contacting the feed.

[ci]: https://github.com/thirathawat/covid-summary-api/actions/workflows/ci.yml
[ci-badge]: https://github.com/thirathawat/covid-summary-api/actions/workflows/ci.yml/badge.svg?branch=main
