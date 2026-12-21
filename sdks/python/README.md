# Python client

Await `client.render()` to get finished image URLs. The SDK handles cached results, retries, and polling.

Install the public wheel:

```bash
python -m pip install https://github.com/Flo4604/render-sdks/releases/download/python/v0.2.2/floatframe_render-0.2.2-py3-none-any.whl
export RENDER_API_KEY="your-api-key"
```

```python
import asyncio
import os
from floatframe_render import RenderClient


async def main():
    async with RenderClient(api_key=os.environ["RENDER_API_KEY"]) as client:
        images = await client.render(inspect_url=os.environ["INSPECT_URL"])
        print(images["preview"])
        print(images["front"])
        print(images["back"])


asyncio.run(main())
```

Python 3.11 or newer is required. The default API URL is `https://api.floatframe.gg`. Set `base_url` to use another server. The client owns an HTTP connection pool. Use its async context manager or call `await client.aclose()`.

## Telemetry

The client reports how long each call took on your side, so slow renders can be traced to the network, polling, retries or the calling process. Turn it off when you create the client:

```python
async with RenderClient(api_key=api_key, telemetry=False) as client:
    ...
```

`telemetry_sample_rate=0.1` keeps it on and reports a tenth of fast, successful calls; the default is a quarter. Failed calls and calls of three seconds or more are always reported. Setting `MEDALBOT_TELEMETRY=0` in the environment turns it off for every client in the process.

Each report covers one call: time to first byte, total time, the API's own `Server-Timing`, retries and their backoff, polls and the time between them, the error code, and the server's request ID, plus connect time for new connections. It never contains your inspect link, API key or image URLs. Reports go to `POST /v1/telemetry/sdk` on the same API with your key, in batches every ten seconds and when the client closes, and a failed report is dropped without affecting the call. `await client.flush_telemetry()` sends them at once.

Every request also names the SDK in `User-Agent` and `X-Medalbot-SDK` and carries a W3C `traceparent`, whether telemetry is on or off, so a support request can quote one call's trace.

## Request options

```python
images = await client.render(
    inspect_url=inspect_url,
    views=["front"],
    format="webp",
    stat_trak=1337,
    timeout=120,
    idempotency_key="listing-123-front-v1",
)
print(images["front"])
```

All three views are requested by default. WebP is lossless; PNG is also available. The result is a dictionary of URL strings, such as `{"front": "https://img.medalbot.cc/..."}`. Only requested views are present. Cache hits and fresh renders return the same shape.

Set `stat_trak` to an integer from 0 to 999999 to override the displayed counter. Omit it or pass `None` to preserve the inspected item's counter. Zero explicitly renders zero. The option also works with `client.renders.create()` and changes only the render, not the Steam item.

Omit `appearance`, pass `None`, or use `appearance="default"` to keep the original lighting. Use `appearance="pattern"` to request pattern lighting:

```python
images = await client.render(
    inspect_url=inspect_url,
    appearance="pattern",
)
```

The option also works with `client.renders.create()`. The server supports pattern appearance for AK-47 preview, front, and back images. Omit `views` to request all three, or provide a subset. Pattern appearance preserves the original preview lighting. The server determines availability; unsupported items return HTTP 422 with code `unsupported_appearance`.

`framing` picks the camera for guns that have a charm camera. Omit it, pass `None`, or use `framing="auto"` to use the charm camera only when the item has a charm. Use `framing="charm"` to use the charm camera for every item of such a gun, with or without a charm, so all its images share one perspective. Use `framing="standard"` to always use the gun's normal camera, even when the item has a charm:

```python
images = await client.render(
    inspect_url=inspect_url,
    framing="charm",
)
```

The option also works with `client.renders.create()`. Any other value raises `ValueError` before the SDK sends the request.

The initial request sends `Prefer: wait=10`. If the render is still pending, the SDK polls at intervals from 500 milliseconds to two seconds. The default 120-second deadline covers submission, retry delays, and polling together. Transport failures and HTTP 429, 502, 503, and 504 receive at most four attempts. Retries keep the same idempotency key. Retry delays honor `Retry-After` up to ten seconds.

## Cancellation and resume

Cancel the asyncio task to stop a local wait. Cancellation raises `asyncio.CancelledError`; shared GPU work continues. A local deadline raises `RenderError` with code `wait_timeout`. Other errors include `code`, `detail`, `render_id`, `request_id`, `idempotency_key`, and `status_code` where available.

```python
from floatframe_render import RenderError

try:
    images = await client.render(inspect_url=inspect_url, timeout=30)
except RenderError as error:
    if error.code != "wait_timeout":
        raise
    if error.render_id:
        images = await client.renders.wait(error.render_id)
    else:
        images = await client.render(
            inspect_url=inspect_url, idempotency_key=error.idempotency_key
        )
```

`client.renders.create()` returns the admitted render without waiting for completion. `client.renders.get(id)` returns its current state. Those methods return `CompletedRender`, `PendingRender`, or `FailedRender` models. Completed renders contain `id` and the URL dictionary `images`. Pending renders contain `id` and `status`. Failed renders contain `id`, `status`, and `error`.

`client.renders.wait(id)` resumes a wait and returns the URL dictionary. Each method accepts a total `timeout` in seconds. Pass `views` to `wait` when you also want to check the original requested views. The SDK unwraps the HTTP response envelope `meta` and `data` for callers. Error request IDs come from `meta.requestId`.

## Development

Run these commands from the repository root:

```bash
uv run --project sdks/python --extra dev pytest sdks/python/tests
uv run --project sdks/python --extra dev mypy --strict sdks/python/src
uv build --project sdks/python
```

## Post the link early

A bot can post an image link before the render finishes. Submit without waiting, with `links=True`, and use `links["front"]` at once:

```python
result = await client.renders.create(
    inspect_url=inspect_url,
    views=["front"],
    links=True,
    idempotency_key="listing-123-front-v1",
)
links = getattr(result, "links", None) or {}
if "front" in links:
    await post_embed(links["front"])
```

The link is final at admission. The image host holds a request for a pending link for up to 20 seconds and answers with the image as soon as it exists, so a chat embed that fetches it a few seconds later gets the image instead of a 404. A render that takes longer than the hold, or fails, answers 503 with `Retry-After: 2`; wait for the finished images instead if your client keeps that response. A completed render's links equal its images, and a failed render has no links. Completion still depends on images, so `render()` and `renders.wait()` keep returning finished images.

`links=True` on `renders.create()` and `renders.get()` sends `Prefer: links`; `PendingRender` and `CompletedRender` expose it as `links`. Until the API enables links, it ignores the preference and the field is absent, so handle a missing link. Once the API returns links by default, the field is present without the option and the option changes nothing. If the API admits the render but cannot prepare its links, it answers 503 `render_links_unavailable` with `Retry-After`. The SDK retries it with the same idempotency key, like other 503 responses. Response parsing ignores fields this SDK version does not know, so a field the API adds later does not break it.

## Keep or delete the images

The API keeps a render's images forever unless you ask otherwise. If you store the images yourself, set `retention_seconds` to keep them for one hour to 30 days, then delete the render once you have saved them:

```python
render = await client.renders.create(
    inspect_url=inspect_url, retention_seconds=3600, links=True
)
images = await client.renders.wait(render.id)
await save_images(images)
await client.renders.delete(render.id)
```

`render()` accepts `retention_seconds` too. Omit it to use your API key's default retention, if it has one. `retention_seconds=None` keeps the images forever even when the key has a default. `renders.delete` succeeds again for a render that is already deleted.

A render with a retention carries ``retain_until`` when links are on. After that time, or after a delete, a read of the render or a replay of its idempotency key fails with a `RenderExpiredError` (a `RenderError` with code `render_expired`), and a batch or lookup entry fails with code `render_expired`. Do not retry it, because the images are gone; submit again with a new idempotency key to render the item again. An image that another caller's render still keeps stays stored until that render's retention ends.

## Image delivery

```python
from floatframe_render import image_url

card = image_url(images["front"], "card")
zoom = image_url(images["front"], "zoom")
```

The public recipes trim transparent padding, treating alpha values above 8 as visible. `small` fits within 500×220 at WebP quality 85, `card` fits within 1000×440 at quality 90, and `zoom` keeps the cropped native dimensions at quality 95. Resizing preserves the aspect ratio and never enlarges the image. The original lossless image stays unchanged.

Helpers accept an absolute HTTP(S) original URL under `/v1/<canonical SHA-256>.webp` or `.png`. They reject credentials, queries, fragments, unknown variants and derivative URLs. They preserve the original origin for custom image domains and make no network request.

## Signed webhooks

Register a public HTTPS receiver with `await client.webhooks.create(url)`. Save the returned webhook as `hook` and store its one-time secret in a secret manager. Set up the receiver before you call `await client.webhooks.verify(hook.id)` to request a challenge.

Verify each POST with `verify_webhook(secret, headers, raw_body)` before you parse or change the body. Reject invalid signatures and timestamps more than five minutes from the current time. For a verified `webhook.challenge`, return HTTP 200 with the exact nonce as plain text. Once the endpoint is active, submit without polling.

```python
render = await client.renders.create(inspect_url=inspect_url, webhook_id=hook.id)
```

Delivery is at least once with bounded retries. For `render.completed` and `render.failed`, store the event with a unique event ID. Return 204 after the write commits or the database confirms a duplicate. Keep IDs for seven days. Fetch the result with your API key and the render ID from the event.

Use `await client.webhooks.update(hook.id, hook.revision, action="pause")` to pause delivery. The same client exposes `get`, `list`, `delete`, `rotate`, `test`, `deliveries`, `delivery`, `retry` and `insights`. Import `verify_webhook` from `floatframe_render`. Store the new secret after rotation or a URL change. Verify the endpoint again after a URL change.
