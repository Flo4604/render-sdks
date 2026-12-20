import { z } from "zod";
import { RenderId } from "./protocol.js";

const hookId = z.string().regex(/^wh_[a-f0-9]{32}$/);
const instant = z.iso.datetime();
const endpoint = z.object({
  id: hookId,
  url: z.url(),
  state: z.enum(["pending", "active", "paused"]),
  revision: z.int().positive(),
  createdAt: instant,
  updatedAt: instant,
  retireAt: instant.nullable(),
  lastSuccess: instant.nullish(),
  lastFailure: z.string().nullish(),
});
const change = endpoint.extend({ secret: z.string().optional() });
const issued = endpoint.extend({ secret: z.string().min(1) });
const accepted = z.object({ id: z.uuid() });
const state = z.enum([
  "waiting",
  "pending",
  "sending",
  "delivered",
  "failed",
  "cancelled",
]);
const delivery = z.object({
  id: z.uuid(),
  eventId: z.string(),
  event: z.string().nullable(),
  state,
  attempts: z.int(),
  failure: z.string().nullable(),
  occurredAt: instant.nullable(),
  createdAt: instant,
  nextRetry: instant.nullable(),
  renderId: RenderId.nullable(),
});
const detail = delivery.extend({
  history: z.array(
    z.object({
      at: instant,
      attempt: z.int(),
      durationMs: z.int(),
      status: z.int().nullable(),
      failure: z.string().nullable(),
    }),
  ),
});
const insights = z.object({
  hour: instant,
  events: z.int(),
  delivered: z.int(),
  failed: z.int(),
  cancelled: z.int(),
  pending: z.int(),
  attempts: z.int(),
  retries: z.int(),
  successRate: z.number(),
  oldestPendingSeconds: z.number().nullable(),
  p50Ms: z.number().nullable(),
  p95Ms: z.number().nullable(),
});
const interval = z.strictObject({
  from: instant.optional(),
  to: instant.optional(),
});
const page = z.strictObject({
  cursor: z.string().optional(),
  limit: z.int().min(1).max(100).optional(),
});
const filters = page.extend({
  ...interval.shape,
  renderId: RenderId.optional(),
  state: state.optional(),
});
const edit = z.union([
  z.strictObject({ url: z.url() }),
  z.strictObject({ action: z.enum(["pause", "resume"]) }),
]);

export type Webhook = z.infer<typeof endpoint>;
export type WebhookDelivery = z.infer<typeof delivery>;
export type WebhookDeliveryDetail = z.infer<typeof detail>;
export type WebhookInsights = z.infer<typeof insights>;
export type WebhookPage<T> = { data: T[]; nextCursor: string | null };

function query(values: Record<string, string | number | undefined>) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(values)) {
    if (value !== undefined) {
      params.set(key, String(value));
    }
  }
  return params.size ? "?" + params.toString() : "";
}
const path = (id: string) => "/" + hookId.parse(id);
const attempt = (id: string, deliveryId: string) =>
  path(id) + "/deliveries/" + z.uuid().parse(deliveryId);

export class Webhooks {
  constructor(
    private readonly request: (
      path: string,
      init: RequestInit,
    ) => Promise<unknown>,
  ) {}
  private async send(
    method: string,
    suffix: string,
    body?: unknown,
    revision?: number,
  ) {
    return this.request("/v1/webhooks" + suffix, {
      method,
      redirect: "error",
      signal: AbortSignal.timeout(30000),
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
      ...(revision === undefined
        ? {}
        : {
            headers: {
              "If-Match": '"' + z.int().positive().parse(revision) + '"',
            },
          }),
    });
  }
  private async one<T>(
    schema: z.ZodType<T>,
    method: string,
    suffix: string,
    body?: unknown,
    revision?: number,
  ): Promise<T> {
    const envelope = z
      .object({ data: z.unknown() })
      .parse(await this.send(method, suffix, body, revision));
    return schema.parse(envelope.data);
  }
  private async many<T>(
    schema: z.ZodType<T>,
    suffix: string,
  ): Promise<WebhookPage<T>> {
    const result = z
      .object({
        data: z.array(schema),
        meta: z.object({ nextCursor: z.string().nullable() }),
      })
      .parse(await this.send("GET", suffix));
    return { data: result.data, nextCursor: result.meta.nextCursor };
  }
  create(url: string) {
    return this.one(issued, "POST", "", { url: z.url().parse(url) });
  }
  list(options: z.input<typeof page> = {}) {
    return this.many(endpoint, query(page.parse(options)));
  }
  get(id: string) {
    return this.one(endpoint, "GET", path(id));
  }
  update(id: string, revision: number, input: z.input<typeof edit>) {
    return this.one(change, "PATCH", path(id), edit.parse(input), revision);
  }
  async delete(id: string): Promise<void> {
    await this.send("DELETE", path(id));
  }
  verify(id: string) {
    return this.one(accepted, "POST", path(id) + "/verify");
  }
  test(id: string) {
    return this.one(accepted, "POST", path(id) + "/test");
  }
  rotate(id: string, immediate = false) {
    return this.one(issued, "POST", path(id) + "/rotate", { immediate });
  }
  deliveries(id: string, options: z.input<typeof filters> = {}) {
    return this.many(
      delivery,
      path(id) + "/deliveries" + query(filters.parse(options)),
    );
  }
  delivery(id: string, deliveryId: string) {
    return this.one(detail, "GET", attempt(id, deliveryId));
  }
  retry(id: string, deliveryId: string) {
    return this.one(accepted, "POST", attempt(id, deliveryId) + "/retry");
  }
  insights(id: string, range: z.input<typeof interval> = {}) {
    return this.one(
      z.array(insights),
      "GET",
      path(id) + "/insights" + query(interval.parse(range)),
    );
  }
}

const eventBase = z.object({
  id: z.string(),
  version: z.literal(1),
  occurredAt: instant,
});
const event = z.discriminatedUnion("type", [
  eventBase.extend({
    type: z.enum(["render.completed", "render.failed"]),
    data: z.object({ renderId: RenderId }),
  }),
  eventBase.extend({
    type: z.literal("webhook.challenge"),
    data: z.object({ nonce: z.string().min(1) }),
  }),
  eventBase.extend({ type: z.literal("webhook.test"), data: z.object({}) }),
]);
export type WebhookEvent = z.infer<typeof event>;

// Pass the untouched body. Deduplicate authenticated render events by id in durable storage.
export async function verifyWebhook(
  secret: string,
  headers: Headers,
  rawBody: Uint8Array,
): Promise<WebhookEvent> {
  const id = headers.get("webhook-id") ?? "";
  const timestamp = headers.get("webhook-timestamp") ?? "";
  const signatures = headers.get("webhook-signature") ?? "";
  const invalid = new Error("Invalid webhook signature or timestamp");
  if (
    !/^evt_[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(id) ||
    !/^\d{1,12}$/.test(timestamp) ||
    Math.abs(Math.floor(Date.now() / 1000) - Number(timestamp)) > 300 ||
    !/^whsec_[A-Za-z0-9+/]{43}=$/.test(secret) ||
    !/^v1,[A-Za-z0-9+/]{43}=( v1,[A-Za-z0-9+/]{43}=)?$/.test(signatures)
  ) {
    throw invalid;
  }
  const decode = (value: string) =>
    Uint8Array.from(atob(value), (c) => c.charCodeAt(0));
  const key = await crypto.subtle.importKey(
    "raw",
    decode(secret.slice(6)),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["verify"],
  );
  const prefix = new TextEncoder().encode(id + "." + timestamp + ".");
  const bytes = new Uint8Array(prefix.length + rawBody.length);
  bytes.set(prefix);
  bytes.set(rawBody, prefix.length);
  for (const token of signatures.split(" ")) {
    if (
      await crypto.subtle.verify("HMAC", key, decode(token.slice(3)), bytes)
    ) {
      const result = event.parse(
        JSON.parse(
          new TextDecoder("utf-8", { fatal: true }).decode(
            bytes.subarray(prefix.length),
          ),
        ),
      );
      if (result.id === id) {
        return result;
      }
    }
  }
  throw invalid;
}
