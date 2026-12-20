package render

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWebhookSignature(t *testing.T) {
	body := []byte(`{"id":"evt_36dece34-71d2-485f-88bd-5ecc62753f41","type":"webhook.challenge","version":1,"occurredAt":"2026-01-01T00:00:00Z","data":{"nonce":"hello"}}`)
	const id = "evt_36dece34-71d2-485f-88bd-5ecc62753f41"
	key := make([]byte, 32)
	encode := base64.StdEncoding.EncodeToString
	secret := "whsec_" + encode(key)
	sign := func(age int64) http.Header {
		stamp := strconv.FormatInt(time.Now().Unix()-age, 10)
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(id + "." + stamp + "."))
		mac.Write(body)
		headers := make(http.Header)
		headers.Set("Webhook-Id", id)
		headers.Set("Webhook-Timestamp", stamp)
		headers.Set("Webhook-Signature", "v1,"+encode(key)+" v1,"+encode(mac.Sum(nil)))
		return headers
	}
	event, err := VerifyWebhook(secret, sign(0), body)
	if err != nil || event.Data.Nonce != "hello" {
		t.Fatalf("rotation: %v, %v", event, err)
	}
	if _, err := VerifyWebhook(secret, sign(350), body); err == nil {
		t.Fatal("accepted stale event")
	}
	if _, err := VerifyWebhook(secret, sign(0), append(body, ' ')); err == nil {
		t.Fatal("accepted modified bytes")
	}
}

func TestWebhookAdmissionAndRevision(t *testing.T) {
	hook := "wh_" + strings.Repeat("a", 32)
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		var obj map[string]any
		if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
			t.Error(err)
		}
		if r.Method == "PATCH" {
			if r.URL.Path != "/v1/webhooks/"+hook || r.Header.Get("If-Match") != `"2"` || obj["action"] != "pause" {
				t.Error("wrong edit request")
			}
			fmt.Fprintf(w, `{"meta":{"requestId":"req_1"},"data":{"id":%q,"revision":3,"state":"paused"}}`, hook)
			return
		}
		if obj["webhookId"] != hook {
			t.Error("missing webhookId")
		}
		writeResult(w, fixture("queued"))
	})
	ctx := context.Background()
	if _, err := client.Create(ctx, RenderRequest{InspectURL: "fixture", WebhookID: hook}); err != nil {
		t.Fatal(err)
	}
	result, err := client.UpdateWebhook(ctx, hook, 2, WebhookUpdate{Action: "pause"})
	if err != nil || result.Revision != 3 {
		t.Fatalf("update: %v, %v", result, err)
	}
}
