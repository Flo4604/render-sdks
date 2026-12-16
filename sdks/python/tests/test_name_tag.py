import json

import httpx
import pytest

from medalbot_render import RenderClient


@pytest.mark.parametrize(
    "options",
    [{}, {"name_tag": None}, {"name_tag": "🐯" * 20}],
)
@pytest.mark.parametrize("wait", [False, True])
async def test_name_tag_submission(options, wait):
    calls = []

    def handler(request):
        calls.append(json.loads(request.content))
        return httpx.Response(
            200,
            json={
                "meta": {"requestId": "req_test"},
                "data": {
                    "id": "rnd_01ARZ3NDEKTSV4RRFFQ69G5FAV",
                    "images": {"front": "https://img.medalbot.cc/test.webp"},
                },
            },
        )

    async with RenderClient(
        api_key="test", transport=httpx.MockTransport(handler)
    ) as client:
        submit = client.render if wait else client.renders.create
        await submit(inspect_url="steam://example", views=["front"], **options)

    expected = {
        "inspectUrl": "steam://example",
        "views": ["front"],
        "format": "webp",
    }
    if "name_tag" in options:
        expected["nameTag"] = options["name_tag"]
    assert calls == [expected]


@pytest.mark.parametrize("name_tag", ["", " ", "\ufeff", "a\nb", "\ud800", "\u2028", "🐯" * 21, 1])
@pytest.mark.parametrize("wait", [False, True])
async def test_invalid_name_tag_does_not_submit(name_tag, wait):
    def handler(request):
        pytest.fail("invalid name_tag must not reach the API")

    async with RenderClient(
        api_key="test", transport=httpx.MockTransport(handler)
    ) as client:
        submit = client.render if wait else client.renders.create
        with pytest.raises(ValueError, match="name_tag must"):
            await submit(inspect_url="steam://example", name_tag=name_tag)
