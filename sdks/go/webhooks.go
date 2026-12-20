package render

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const uuidPattern = "[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}"

var hookID = regexp.MustCompile("^wh_[0-9a-f]{32}$")
var deliveryID = regexp.MustCompile("^" + uuidPattern + "$")
var eventID = regexp.MustCompile("^evt_" + uuidPattern + "$")
var timestampPattern = regexp.MustCompile("^[0-9]{1,12}$")
var signaturePattern = regexp.MustCompile("^v1,[A-Za-z0-9+/]{43}=( v1,[A-Za-z0-9+/]{43}=)?$")

// Webhook.Secret is returned only on creation, URL replacement or rotation.
type Webhook struct {
	ID          string     `json:"id"`
	URL         string     `json:"url"`
	State       string     `json:"state"`
	Revision    int        `json:"revision"`
	CreatedAt   time.Time  `json:"createdAt"`
	UpdatedAt   time.Time  `json:"updatedAt"`
	RetireAt    *time.Time `json:"retireAt"`
	LastSuccess *time.Time `json:"lastSuccess"`
	LastFailure string     `json:"lastFailure"`
	Secret      string     `json:"secret,omitempty"`
}

type WebhookUpdate struct {
	URL    string `json:"url,omitempty"`
	Action string `json:"action,omitempty"`
}
type WebhookAttempt struct {
	At         time.Time `json:"at"`
	Attempt    int       `json:"attempt"`
	DurationMs int       `json:"durationMs"`
	Status     *int      `json:"status"`
	Failure    string    `json:"failure"`
}
type WebhookDelivery struct {
	ID         string           `json:"id"`
	EventID    string           `json:"eventId"`
	Event      string           `json:"event"`
	State      string           `json:"state"`
	Attempts   int              `json:"attempts"`
	Failure    string           `json:"failure"`
	RenderID   string           `json:"renderId"`
	CreatedAt  time.Time        `json:"createdAt"`
	OccurredAt *time.Time       `json:"occurredAt"`
	NextRetry  *time.Time       `json:"nextRetry"`
	History    []WebhookAttempt `json:"history"`
}
type WebhookInsights struct {
	Hour                                                             time.Time `json:"hour"`
	Events, Delivered, Failed, Cancelled, Pending, Attempts, Retries int
	SuccessRate                                                      float64  `json:"successRate"`
	OldestPendingSeconds                                             *float64 `json:"oldestPendingSeconds"`
	P50Ms                                                            *float64 `json:"p50Ms"`
	P95Ms                                                            *float64 `json:"p95Ms"`
}
type WebhookPage[T any] struct {
	Data       []T
	NextCursor string
}
type WebhookListOptions struct {
	Cursor string
	Limit  int
}
type WebhookRange struct{ From, To time.Time }
type DeliveryOptions struct {
	Cursor, RenderID, State string
	Limit                   int
	From, To                time.Time
}

func (o DeliveryOptions) query() string {
	q := url.Values{}
	for k, v := range map[string]string{"cursor": o.Cursor, "renderId": o.RenderID, "state": o.State} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if o.Limit != 0 {
		q.Set("limit", strconv.Itoa(o.Limit))
	}
	for k, v := range map[string]time.Time{"from": o.From, "to": o.To} {
		if !v.IsZero() {
			q.Set(k, v.UTC().Format(time.RFC3339Nano))
		}
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// Webhook writes are sent once. A lost response can mean the server already rotated the key.
func (c *Client) webhook(ctx context.Context, method, path string, body any, revision int, out any) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var input io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return "", err
		}
		input = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+"/v1/webhooks"+path, input)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("X-Medalbot-SDK", sdkHeader)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if revision > 0 {
		req.Header.Set("If-Match", fmt.Sprintf(`"%d"`, revision))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", contextError(ctx.Err())
		}
		return "", &Error{Code: "network_error", Detail: "Webhook request failed", cause: err}
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", responseError(resp, payload)
	}
	if resp.StatusCode == 204 && out == nil {
		return "", nil
	}
	var envelope struct {
		Meta struct {
			NextCursor string `json:"nextCursor"`
			RequestID  string `json:"requestId"`
		} `json:"meta"`
		Data json.RawMessage `json:"data"`
	}
	if len(payload) > maxResponseBytes || json.Unmarshal(payload, &envelope) != nil || envelope.Meta.RequestID == "" || string(envelope.Data) == "null" || json.Unmarshal(envelope.Data, out) != nil {
		return "", &Error{Code: "invalid_response", Detail: "Invalid webhook response", RequestID: resp.Header.Get("X-Request-Id")}
	}
	return envelope.Meta.NextCursor, nil
}

func (c *Client) webhookChange(ctx context.Context, method, path string, body any, revision int) (*Webhook, error) {
	var result Webhook
	if _, err := c.webhook(ctx, method, path, body, revision, &result); err != nil {
		return nil, err
	}
	if !hookID.MatchString(result.ID) || result.Revision < 1 {
		return nil, &Error{Code: "invalid_response", Detail: "Invalid webhook"}
	}
	return &result, nil
}
func (c *Client) CreateWebhook(ctx context.Context, target string) (*Webhook, error) {
	return c.webhookChange(ctx, "POST", "", map[string]string{"url": target}, 0)
}
func (c *Client) GetWebhook(ctx context.Context, id string) (*Webhook, error) {
	if !hookID.MatchString(id) {
		return nil, invalidInput("Invalid webhook ID")
	}
	return c.webhookChange(ctx, "GET", "/"+id, nil, 0)
}
func (c *Client) ListWebhooks(ctx context.Context, options WebhookListOptions) (WebhookPage[Webhook], error) {
	var result WebhookPage[Webhook]
	next, err := c.webhook(ctx, "GET", DeliveryOptions{Cursor: options.Cursor, Limit: options.Limit}.query(), nil, 0, &result.Data)
	result.NextCursor = next
	return result, err
}
func (c *Client) UpdateWebhook(ctx context.Context, id string, revision int, update WebhookUpdate) (*Webhook, error) {
	if !hookID.MatchString(id) || revision < 1 || (update.URL == "") == (update.Action == "") || (update.Action != "" && update.Action != "pause" && update.Action != "resume") {
		return nil, invalidInput("Invalid webhook ID, revision or change")
	}
	return c.webhookChange(ctx, "PATCH", "/"+id, update, revision)
}
func (c *Client) DeleteWebhook(ctx context.Context, id string) error {
	if !hookID.MatchString(id) {
		return invalidInput("Invalid webhook ID")
	}
	_, err := c.webhook(ctx, "DELETE", "/"+id, nil, 0, nil)
	return err
}
func (c *Client) RotateWebhook(ctx context.Context, id string, immediate bool) (*Webhook, error) {
	if !hookID.MatchString(id) {
		return nil, invalidInput("Invalid webhook ID")
	}
	return c.webhookChange(ctx, "POST", "/"+id+"/rotate", map[string]bool{"immediate": immediate}, 0)
}
func (c *Client) enqueueWebhook(ctx context.Context, id, action string) (string, error) {
	if !hookID.MatchString(id) {
		return "", invalidInput("Invalid webhook ID")
	}
	var result struct {
		ID string `json:"id"`
	}
	_, err := c.webhook(ctx, "POST", "/"+id+"/"+action, nil, 0, &result)
	if err == nil && !deliveryID.MatchString(result.ID) {
		return "", &Error{Code: "invalid_response", Detail: "Missing delivery ID"}
	}
	return result.ID, err
}
func (c *Client) VerifyWebhook(ctx context.Context, id string) (string, error) {
	return c.enqueueWebhook(ctx, id, "verify")
}
func (c *Client) TestWebhook(ctx context.Context, id string) (string, error) {
	return c.enqueueWebhook(ctx, id, "test")
}
func (c *Client) RetryWebhookDelivery(ctx context.Context, id, delivery string) (string, error) {
	if !deliveryID.MatchString(delivery) {
		return "", invalidInput("Invalid delivery ID")
	}
	return c.enqueueWebhook(ctx, id, "deliveries/"+delivery+"/retry")
}
func (c *Client) ListWebhookDeliveries(ctx context.Context, id string, options DeliveryOptions) (WebhookPage[WebhookDelivery], error) {
	var result WebhookPage[WebhookDelivery]
	if !hookID.MatchString(id) {
		return result, invalidInput("Invalid webhook ID")
	}
	next, err := c.webhook(ctx, "GET", "/"+id+"/deliveries"+options.query(), nil, 0, &result.Data)
	result.NextCursor = next
	return result, err
}
func (c *Client) GetWebhookDelivery(ctx context.Context, id, delivery string) (*WebhookDelivery, error) {
	if !hookID.MatchString(id) || !deliveryID.MatchString(delivery) {
		return nil, invalidInput("Invalid webhook or delivery ID")
	}
	var result WebhookDelivery
	if _, err := c.webhook(ctx, "GET", "/"+id+"/deliveries/"+delivery, nil, 0, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
func (c *Client) WebhookInsights(ctx context.Context, id string, interval WebhookRange) ([]WebhookInsights, error) {
	if !hookID.MatchString(id) {
		return nil, invalidInput("Invalid webhook ID")
	}
	var result []WebhookInsights
	_, err := c.webhook(ctx, "GET", "/"+id+"/insights"+DeliveryOptions{From: interval.From, To: interval.To}.query(), nil, 0, &result)
	return result, err
}

type WebhookEvent struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Version    int       `json:"version"`
	OccurredAt time.Time `json:"occurredAt"`
	Data       struct {
		RenderID string `json:"renderId"`
		Nonce    string `json:"nonce"`
	} `json:"data"`
}

// VerifyWebhook authenticates an incoming raw body. Deduplicate accepted render events by ID.
func VerifyWebhook(secret string, headers http.Header, rawBody []byte) (*WebhookEvent, error) {
	invalid := errors.New("invalid webhook signature, timestamp or event")
	for _, name := range []string{"Webhook-Id", "Webhook-Timestamp", "Webhook-Signature"} {
		if len(headers.Values(name)) != 1 {
			return nil, invalid
		}
	}
	id, stamp, signatures := headers.Get("Webhook-Id"), headers.Get("Webhook-Timestamp"), headers.Get("Webhook-Signature")
	ts, err := strconv.ParseInt(stamp, 10, 64)
	now := time.Now().Unix()
	if err != nil || !timestampPattern.MatchString(stamp) || ts < now-300 || ts > now+300 || !eventID.MatchString(id) || !signaturePattern.MatchString(signatures) || !strings.HasPrefix(secret, "whsec_") {
		return nil, invalid
	}
	key, err := base64.StdEncoding.DecodeString(secret[6:])
	if err != nil || len(key) != 32 {
		return nil, invalid
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(rawBody)
	expected := mac.Sum(nil)
	for _, token := range strings.Split(signatures, " ") {
		sig, err := base64.StdEncoding.DecodeString(token[3:])
		if err != nil || !hmac.Equal(expected, sig) {
			continue
		}
		var event WebhookEvent
		if json.Unmarshal(rawBody, &event) != nil || event.ID != id || event.Version != 1 || event.OccurredAt.IsZero() {
			return nil, invalid
		}
		switch event.Type {
		case "render.completed", "render.failed":
			if !renderIDPattern.MatchString(event.Data.RenderID) {
				return nil, invalid
			}
		case "webhook.challenge":
			if event.Data.Nonce == "" {
				return nil, invalid
			}
		case "webhook.test":
		default:
			return nil, invalid
		}
		return &event, nil
	}
	return nil, invalid
}
