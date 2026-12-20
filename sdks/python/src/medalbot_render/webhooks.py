"""Webhook management and receiver authentication."""

from __future__ import annotations

import base64
import builtins
import hmac
import re
import time
from collections.abc import Mapping
from dataclasses import dataclass
from datetime import datetime
from typing import Generic, Literal, TypeVar

import httpx
from pydantic import BaseModel, ConfigDict, Field, ValidationError
from pydantic.alias_generators import to_camel

from .models import RenderError, RenderId, render_error

T = TypeVar("T")
_UUID = r"[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}"


def hook_id(value: str) -> str:
    if not re.fullmatch(r"wh_[a-f0-9]{32}", value):
        raise ValueError("Invalid webhook ID")
    return value


def _delivery(id: str, delivery_id: str) -> str:
    if not re.fullmatch(_UUID, delivery_id):
        raise ValueError("Invalid delivery ID")
    return f"/{hook_id(id)}/deliveries/{delivery_id}"


class _Wire(BaseModel):
    model_config = ConfigDict(alias_generator=to_camel, frozen=True, extra="ignore")


class Webhook(_Wire):
    id: str
    url: str
    state: Literal["pending", "active", "paused"]
    revision: int
    created_at: datetime
    updated_at: datetime
    retire_at: datetime | None
    last_success: datetime | None = None
    last_failure: str | None = None
    secret: str | None = Field(default=None, repr=False)


class WebhookAttempt(_Wire):
    at: datetime
    attempt: int
    duration_ms: int
    status: int | None
    failure: str | None


class WebhookDelivery(_Wire):
    id: str
    event_id: str
    event: str | None
    state: str
    attempts: int
    failure: str | None
    occurred_at: datetime | None
    created_at: datetime
    next_retry: datetime | None
    render_id: RenderId | None
    history: list[WebhookAttempt] | None = None


class WebhookInsights(_Wire):
    hour: datetime
    events: int
    delivered: int
    failed: int
    cancelled: int
    pending: int
    attempts: int
    retries: int
    success_rate: float
    oldest_pending_seconds: float | None
    p50_ms: float | None
    p95_ms: float | None


@dataclass(frozen=True)
class WebhookPage(Generic[T]):
    data: list[T]
    next_cursor: str | None


class _Accepted(_Wire):
    id: str


class _Meta(_Wire):
    request_id: str
    next_cursor: str | None = None


class _Envelope(_Wire, Generic[T]):
    data: T
    meta: _Meta


class Webhooks:
    def __init__(self, http: httpx.AsyncClient) -> None:
        self._http = http

    async def _send(
        self,
        method: str,
        path: str = "",
        *,
        body: dict[str, object] | None = None,
        revision: int | None = None,
        params: dict[str, str | int | None] | None = None,
    ) -> object:
        headers = {}
        if revision is not None:
            if type(revision) is not int or revision < 1:
                raise ValueError("Invalid webhook revision")
            headers["If-Match"] = f'"{revision}"'
        try:
            response = await self._http.request(
                method,
                "/v1/webhooks" + path,
                headers=headers,
                json=body,
                params={k: v for k, v in (params or {}).items() if v is not None},
            )
        except httpx.TransportError:
            raise RenderError("transport_error", "Webhook request failed") from None
        if response.status_code == 204:
            return None
        try:
            result = response.json()
        except ValueError:
            result = None
        if not response.is_success:
            error = result.get("error") if isinstance(result, dict) else None
            if not isinstance(error, dict):
                error = {}
            raise render_error(
                error.get("code") or f"http_{response.status_code}",
                error.get("detail") or error.get("message") or "Webhook request failed",
                status_code=response.status_code,
                request_id=response.headers.get("x-request-id"),
            )
        return result

    async def create(self, url: str) -> Webhook:
        return _parse(
            _Envelope[Webhook], await self._send("POST", body={"url": url})
        ).data

    async def list(
        self, *, cursor: str | None = None, limit: int | None = None
    ) -> WebhookPage[Webhook]:
        envelope = _parse(
            _Envelope[list[Webhook]],
            await self._send("GET", params={"cursor": cursor, "limit": limit}),
        )
        return WebhookPage(envelope.data, envelope.meta.next_cursor)

    async def get(self, id: str) -> Webhook:
        return _parse(
            _Envelope[Webhook], await self._send("GET", "/" + hook_id(id))
        ).data

    async def update(
        self,
        id: str,
        revision: int,
        *,
        url: str | None = None,
        action: Literal["pause", "resume"] | None = None,
    ) -> Webhook:
        if (url is None) == (action is None) or revision is None:
            raise ValueError("Provide a revision and either url or action")
        return _parse(
            _Envelope[Webhook],
            await self._send(
                "PATCH",
                "/" + hook_id(id),
                revision=revision,
                body={"url": url} if url is not None else {"action": action},
            ),
        ).data

    async def delete(self, id: str) -> None:
        await self._send("DELETE", "/" + hook_id(id))

    async def verify(self, id: str) -> str:
        return _parse(
            _Envelope[_Accepted], await self._send("POST", f"/{hook_id(id)}/verify")
        ).data.id

    async def test(self, id: str) -> str:
        return _parse(
            _Envelope[_Accepted], await self._send("POST", f"/{hook_id(id)}/test")
        ).data.id

    async def rotate(self, id: str, *, immediate: bool = False) -> Webhook:
        return _parse(
            _Envelope[Webhook],
            await self._send(
                "POST", f"/{hook_id(id)}/rotate", body={"immediate": immediate}
            ),
        ).data

    async def deliveries(
        self,
        id: str,
        *,
        cursor: str | None = None,
        limit: int | None = None,
        render_id: str | None = None,
        state: str | None = None,
        from_: str | None = None,
        to: str | None = None,
    ) -> WebhookPage[WebhookDelivery]:
        result = _parse(
            _Envelope[list[WebhookDelivery]],
            await self._send(
                "GET",
                f"/{hook_id(id)}/deliveries",
                params={
                    "cursor": cursor,
                    "limit": limit,
                    "renderId": render_id,
                    "state": state,
                    "from": from_,
                    "to": to,
                },
            ),
        )
        return WebhookPage(result.data, result.meta.next_cursor)

    async def delivery(self, id: str, delivery_id: str) -> WebhookDelivery:
        return _parse(
            _Envelope[WebhookDelivery],
            await self._send("GET", _delivery(id, delivery_id)),
        ).data

    async def retry(self, id: str, delivery_id: str) -> str:
        return _parse(
            _Envelope[_Accepted],
            await self._send("POST", _delivery(id, delivery_id) + "/retry"),
        ).data.id

    async def insights(
        self, id: str, *, from_: str | None = None, to: str | None = None
    ) -> builtins.list[WebhookInsights]:
        return _parse(
            _Envelope[list[WebhookInsights]],
            await self._send(
                "GET", f"/{hook_id(id)}/insights", params={"from": from_, "to": to}
            ),
        ).data


M = TypeVar("M", bound=BaseModel)


def _parse(model: type[M], value: object) -> M:
    try:
        return model.model_validate(value)
    except ValidationError:
        raise RenderError("invalid_response", "Invalid webhook response") from None


class WebhookEventData(_Wire):
    render_id: RenderId | None = None
    nonce: str | None = None


class WebhookEvent(_Wire):
    id: str
    version: Literal[1]
    type: Literal[
        "render.completed", "render.failed", "webhook.challenge", "webhook.test"
    ]
    occurred_at: datetime
    data: WebhookEventData


def verify_webhook(
    secret: str, headers: Mapping[str, str], raw_body: bytes
) -> WebhookEvent:
    """Authenticate raw bytes before parsing. Deduplicate render events by ID."""
    fields = {}
    for key, value in headers.items():
        name = key.lower()
        if name in ("webhook-id", "webhook-timestamp", "webhook-signature"):
            if name in fields:
                raise ValueError("Duplicate webhook header")
            fields[name] = value
    id = fields.get("webhook-id", "")
    stamp = fields.get("webhook-timestamp", "")
    signatures = fields.get("webhook-signature", "")
    invalid = ValueError("Invalid webhook signature or timestamp")
    if (
        not re.fullmatch("evt_" + _UUID, id)
        or not re.fullmatch("[0-9]{1,12}", stamp)
        or abs(int(time.time()) - int(stamp)) > 300
        or not re.fullmatch(r"whsec_[A-Za-z0-9+/]{43}=", secret)
        or not re.fullmatch(
            r"v1,[A-Za-z0-9+/]{43}=( v1,[A-Za-z0-9+/]{43}=)?", signatures
        )
    ):
        raise invalid
    expected = hmac.digest(
        base64.b64decode(secret[6:]), f"{id}.{stamp}.".encode() + raw_body, "sha256"
    )
    if not any(
        hmac.compare_digest(expected, base64.b64decode(part[3:]))
        for part in signatures.split(" ")
    ):
        raise invalid
    event = WebhookEvent.model_validate_json(raw_body)
    if (
        event.id != id
        or (event.type.startswith("render.") and not event.data.render_id)
        or (event.type == "webhook.challenge" and not event.data.nonce)
    ):
        raise invalid
    return event
