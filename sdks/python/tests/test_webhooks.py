import base64
import hmac
import json
import time

import httpx
import pytest

from floatframe_render import RenderClient, RenderError, verify_webhook


def test_challenge_rotation_freshness_and_raw_bytes():
    body = b'{"id":"evt_36dece34-71d2-485f-88bd-5ecc62753f41","type":"webhook.challenge","version":1,"occurredAt":"2026-01-01T00:00:00Z","data":{"nonce":"hello"}}'
    event_id = json.loads(body)["id"]
    key = bytes(32)
    encoded = base64.b64encode(key).decode()
    secret = "whsec_" + encoded

    def sign(age):
        stamp = str(int(time.time()) - age)
        digest = hmac.digest(key, f"{event_id}.{stamp}.".encode() + body, "sha256")
        return {
            "Webhook-Id": event_id,
            "Webhook-Timestamp": stamp,
            "Webhook-Signature": f"v1,{encoded} v1,{base64.b64encode(digest).decode()}",
        }

    assert verify_webhook(secret, sign(0), body).data.nonce == "hello"
    with pytest.raises(ValueError):
        verify_webhook(secret, sign(350), body)
    with pytest.raises(ValueError):
        verify_webhook(secret, sign(0), body + b" ")


async def test_admission_revision_pagination_and_no_rotation_retry():
    hook = "wh_" + "a" * 32
    rotations = 0

    async def handler(request):
        nonlocal rotations
        meta = {"requestId": "req_1", "nextCursor": "next"}
        assert request.headers["Authorization"] == "Bearer test"
        if request.url.path == "/v1/renders":
            assert json.loads(request.content)["webhookId"] == hook
            data = {"id": "rnd_" + "b" * 32, "status": "queued"}
        elif request.method == "PATCH":
            assert request.headers["If-Match"] == '"2"'
            assert json.loads(request.content) == {"action": "pause"}
            data = {
                "id": hook,
                "url": "https://example.org/hook",
                "state": "paused",
                "revision": 3,
                "createdAt": "2026-01-01T00:00:00Z",
                "updatedAt": "2026-01-01T00:00:00Z",
                "retireAt": None,
            }
        elif request.url.path.endswith("/rotate"):
            rotations += 1
            return httpx.Response(503)
        else:
            assert request.url.params["state"] == "failed"
            data = []
        return httpx.Response(200, json={"meta": meta, "data": data})

    async with RenderClient(
        api_key="test", transport=httpx.MockTransport(handler), telemetry=False
    ) as client:
        await client.renders.create(inspect_url="fixture", webhook_id=hook)
        assert (await client.webhooks.update(hook, 2, action="pause")).revision == 3
        assert (
            await client.webhooks.deliveries(hook, state="failed")
        ).next_cursor == "next"
        with pytest.raises(RenderError):
            await client.webhooks.rotate(hook)
        assert rotations == 1
