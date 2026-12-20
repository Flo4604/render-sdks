import test from "node:test";
import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import { RenderClient, verifyWebhook } from "../src/client.js";

const uuid = "36dece34-71d2-485f-88bd-5ecc62753f41";
const id = "evt_" + uuid;
const now = "2026-01-01T00:00:00Z";
const hook = "wh_" + "a".repeat(32);
const renderId = "rnd_" + "b".repeat(32);

test("authenticate exact challenge bytes during rotation and reject stale or mismatched events", async () => {
  const key = Buffer.alloc(32, 7);
  const secret = "whsec_" + key.toString("base64");
  const body = Buffer.from(
    JSON.stringify({
      id,
      version: 1,
      type: "webhook.challenge",
      occurredAt: now,
      data: { nonce: "hello" },
    }) + "\n",
  );
  function sign(age = 0, headerId = id) {
    const stamp = String(Math.floor(Date.now() / 1000) - age);
    const digest = createHmac("sha256", key)
      .update(headerId + "." + stamp + ".")
      .update(body)
      .digest("base64");
    return new Headers({
      "webhook-id": headerId,
      "webhook-timestamp": stamp,
      "webhook-signature":
        "v1," + Buffer.alloc(32).toString("base64") + " v1," + digest,
    });
  }
  assert.deepEqual((await verifyWebhook(secret, sign(), body)).data, {
    nonce: "hello",
  });
  await assert.rejects(verifyWebhook(secret, sign(), body.subarray(0, -1)));
  await assert.rejects(verifyWebhook(secret, sign(350), body));
  await assert.rejects(
    verifyWebhook(secret, sign(0, id.slice(0, -1) + "2"), body),
  );
});

test("manage a webhook, submit a render and inspect its delivery", async () => {
  const url = "https://example.org/hook";
  const endpoint = {
    id: hook,
    url,
    state: "active",
    revision: 2,
    createdAt: now,
    updatedAt: now,
    retireAt: null,
  };
  const delivery = {
    id: uuid,
    eventId: id,
    event: "render.completed",
    state: "delivered",
    attempts: 1,
    failure: null,
    occurredAt: now,
    createdAt: now,
    nextRetry: null,
    renderId,
  };
  let rotations = 0;
  const client = new RenderClient({
    apiKey: "test",
    telemetry: false,
    fetch: async (input, init) => {
      const req = new Request(input, init);
      const path = new URL(req.url);
      assert.equal(req.headers.get("authorization"), "Bearer test");
      const reply = (data: unknown) =>
        Response.json({
          meta: { requestId: "req_1", nextCursor: "next" },
          data,
        });
      switch (
        req.method +
        " " +
        path.pathname.replace(hook, "hook").replace(uuid, "delivery")
      ) {
        case "POST /v1/webhooks":
          assert.deepEqual(await req.json(), { url });
          return reply({ ...endpoint, secret: "issued" });
        case "GET /v1/webhooks":
          return reply([endpoint]);
        case "GET /v1/webhooks/hook":
          return reply(endpoint);
        case "PATCH /v1/webhooks/hook":
          assert.equal(req.headers.get("if-match"), '"2"');
          assert.deepEqual(await req.json(), { action: "pause" });
          return reply({ ...endpoint, state: "paused" });
        case "POST /v1/webhooks/hook/rotate":
          rotations++;
          return new Response(null, { status: 503 });
        case "POST /v1/webhooks/hook/test":
        case "POST /v1/webhooks/hook/verify":
        case "POST /v1/webhooks/hook/deliveries/delivery/retry":
          return reply({ id: uuid });
        case "GET /v1/webhooks/hook/deliveries":
          assert.equal(path.searchParams.get("renderId"), renderId);
          return reply([delivery]);
        case "GET /v1/webhooks/hook/deliveries/delivery":
          return reply({ ...delivery, history: [] });
        case "GET /v1/webhooks/hook/insights":
          return reply([]);
        case "DELETE /v1/webhooks/hook":
          return new Response(null, { status: 204 });
        case "POST /v1/renders":
          assert.equal((await req.json()).webhookId, hook);
          return reply({ id: renderId, status: "queued" });
        default:
          throw new Error(req.url);
      }
    },
  });
  const api = client.webhooks;
  assert.equal((await api.create(url)).secret, "issued");
  assert.equal((await api.list()).nextCursor, "next");
  assert.equal((await api.get(hook)).revision, 2);
  assert.equal(
    (await api.update(hook, 2, { action: "pause" })).state,
    "paused",
  );
  await assert.rejects(api.rotate(hook));
  assert.equal(rotations, 1);
  assert.equal((await api.verify(hook)).id, uuid);
  assert.equal((await api.test(hook)).id, uuid);
  await client.renders.create({ inspectUrl: "fixture", webhookId: hook });
  assert.equal((await api.deliveries(hook, { renderId })).data[0]?.eventId, id);
  assert.deepEqual((await api.delivery(hook, uuid)).history, []);
  assert.equal((await api.retry(hook, uuid)).id, uuid);
  assert.deepEqual(await api.insights(hook), []);
  await api.delete(hook);
});

test("batch preserves each webhook ID and rejects invalid IDs before sending", async () => {
  let calls = 0;
  const client = new RenderClient({
    apiKey: "test",
    telemetry: false,
    fetch: async (_, init) => {
      calls++;
      const { requests } = JSON.parse(String(init?.body));
      assert.equal(requests[0].request.webhookId, hook);
      assert.equal("webhookId" in requests[1].request, false);
      const queued = { id: renderId, status: "queued" };
      return Response.json({
        meta: { requestId: "req_1" },
        data: { renders: [queued, queued] },
      });
    },
  });
  await client.renders.batch([
    {
      request: { inspectUrl: "first", webhookId: hook },
      idempotencyKey: "first",
    },
    { request: { inspectUrl: "second" }, idempotencyKey: "second" },
  ]);
  await assert.rejects(
    client.renders.create({ inspectUrl: "first", webhookId: "invalid" }),
  );
  assert.equal(calls, 1);
});
