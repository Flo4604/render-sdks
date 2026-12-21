# Changes

## TypeScript package name in 0.2.2

Install `@floatframe/render` and update your imports. The client API and keys stay the same. Existing applications can keep using `@medalbot/render@0.2.1`.

## FloatFrame API in 0.2.1

TypeScript, Python, Go and C# now use `https://api.floatframe.gg` by default. Existing keys and clients that use `https://render.medalbot.cc` continue to work.

## Signed render webhooks in 0.2.0

TypeScript, Python, Go and C# now support per-render webhooks. Each client can manage endpoints, rotate secrets, verify signed callbacks, inspect delivery attempts, retry failed deliveries and read hourly metrics. TypeScript also accepts a different webhook for each batch item. Existing polling calls still work.

## Framing

| SDK | Version |
| --- | --- |
| TypeScript | 0.1.8 |
| Python | 0.1.8 |
| Go | 0.1.8 |
| C# | 0.1.6 |

A render request can pick the camera for a gun that has a charm camera, so a charmed and an uncharmed item of the same gun can show the gun at the same size. The wire field is `framing` in every SDK, with three values. `auto` uses the charm camera only when the item has a charm, which is also what omitting the field does. `charm` uses the charm camera for every item of such a gun, with or without a charm. `standard` always uses the gun's normal camera, even when the item has a charm. TypeScript uses `framing` with the exported `Framing` type, Python uses the `framing` keyword with the exported `Framing` literal, Go uses `Framing: render.FramingCharm` (`FramingAuto`, `FramingCharm`, `FramingStandard`) and C# uses `Framing = RenderFraming.Charm`. Each SDK rejects any other value before it sends the request. In TypeScript, `framing` also works inside `renders.batch` requests.

## Retention and deletion

| SDK | Version |
| --- | --- |
| TypeScript | 0.1.7 |
| Python | 0.1.7 |
| Go | 0.1.7 |
| C# | 0.1.5 |

A render request can set how long the API keeps its images and item data, from 3600 seconds (one hour) to 2592000 seconds (30 days). TypeScript uses `retentionSeconds`, Python uses `retention_seconds`, Go uses `Retention: render.RetainFor(d)` and C# uses `Retention = RenderRetention.For(d)`. The wire field is `retentionSeconds` in every SDK. Omitting it applies the API key's default retention, else the API keeps the images forever. An explicit null (`null`, `None`, `render.RetainForever()`, `RenderRetention.Forever`) keeps them forever even when the key has a default.

`DELETE /v1/renders/{id}` ends a retention at once: `renders.delete` in TypeScript and Python, `Delete` in Go and `DeleteAsync` in C#. It succeeds again for a deleted render. Completed and pending render data carry the optional `retainUntil` timestamp when links are on.

A read or idempotent replay of an expired or deleted render answers HTTP 410 `render_expired`. The SDKs raise a typed error for it and never retry it: `RenderExpiredError` in TypeScript and Python, an `*Error` matching `errors.Is(err, render.ErrRenderExpired)` in Go, and `RenderExpiredException` in C#. `wait` raises the same error when a polled render failed with `render_expired`. Existing handlers still catch it, because it is a `RenderError`, `*Error` or `RenderException` as before.

## Identification and telemetry

| SDK | Version |
| --- | --- |
| TypeScript | 0.1.7 |
| Python | 0.1.7 |
| Go | 0.1.7 |
| C# | 0.1.5 |

Every request sends `User-Agent: medalbot-render-<language>/<version> (<runtime>/<version>; <os>)`, `X-Medalbot-SDK: <language>/<version>` and a W3C `traceparent` whose trace ID is fixed for one call. Unless the caller turns it off, each call reports its timings to `POST /v1/telemetry/sdk` with the caller's key: total time, HTTP time, time to first byte, the API's `Server-Timing`, retries and backoff, polls and the wait between them, the error code and the server request ID. Python and Go add connect time; Go also adds DNS and TLS time. Reports are sampled (a quarter of fast, successful calls; every failed call and every call of three seconds or more), batched, and dropped on failure. Turn it off with the client option (`telemetry: false`, `telemetry=False`, `DisableTelemetry: true`, `Telemetry = false`) or `MEDALBOT_TELEMETRY=0`.

## Render links

| SDK | Version |
| --- | --- |
| TypeScript | 0.1.6 |
| Python | 0.1.6 |
| Go | 0.1.6 |
| C# | 0.1.4 |

Pending and completed render states expose an optional `links` map, one URL per requested view, final at admission. A completed render's links equal its images, and failed renders have none. Completion still depends on `images`. A request option sends `Prefer: links`: `links` in TypeScript (`renders.create`, `get`, `batch`, `lookup`) and Python (`renders.create`, `renders.get`), `SubmitOptions.Links` and `GetOptions.Links` in Go, and `RenderOptions.Links` in C#. With the wait of a full render it becomes `Prefer: wait=10, links`. Once the API returns links by default, the option changes nothing.

Response parsing ignores fields the SDK does not know, so the API can add a field without breaking published clients. The SDKs still validate every field they read. HTTP 503 `render_links_unavailable` retries with `Retry-After` and the same idempotency key, like other 503 responses.

## Public image variants

| SDK | Version |
| --- | --- |
| TypeScript | 0.1.4 |
| Python | 0.1.4 |
| Go | 0.1.4 |
| C# | 0.1.2 |

All SDKs include a pure URL helper for the fixed `small`, `card` and `zoom` image variants. The helpers preserve custom image origins, validate canonical original image URLs and leave the lossless original unchanged. The render response remains a map of view names to original URLs.

## StatTrak overrides

| SDK | Version |
| --- | --- |
| TypeScript | 0.1.3 |
| Python | 0.1.3 |
| Go | 0.1.3 |
| C# | 0.1.1 |

All four SDKs accept an optional StatTrak kill counter for render requests. TypeScript uses `statTrak`, Python uses `stat_trak`, and Go and C# use `StatTrak`. The wire field is `statTrak` in every SDK.

The override accepts integers from 0 to 999999. Explicit zero renders a zero counter; omission preserves the inspected value. It changes the image only, and the API rejects items without a StatTrak kill counter. Changed counters use separate cached renders.
