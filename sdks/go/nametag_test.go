package render

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNameTagSubmission(t *testing.T) {
	name := strings.Repeat("🐯", 20)
	cases := []struct {
		tag  *NameTag
		want string
	}{
		{nil, ""},
		{ClearNameTag(), "null"},
		{SetNameTag(name), strconv.Quote(name)},
	}
	for _, tc := range cases {
		for _, wait := range []bool{false, true} {
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}

				value, present := body["nameTag"]
				if present != (tc.want != "") || string(value) != tc.want {
					t.Errorf("nameTag = %s, want %s", value, tc.want)
				}

				writeResult(w, fixture("completed"))
			})
			input := RenderRequest{InspectURL: testInput.InspectURL, NameTag: tc.tag}
			var err error
			if wait {
				_, err = client.Render(context.Background(), input)
			} else {
				_, err = client.Create(context.Background(), input)
			}

			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestInvalidNameTagDoesNotSubmit(t *testing.T) {
	var calls atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	})
	for _, nameTag := range []string{"", " ", "\ufeff", "a\nb", "\xff", "\u2028", strings.Repeat("🐯", 21)} {
		input := RenderRequest{InspectURL: testInput.InspectURL, NameTag: SetNameTag(nameTag)}
		_, err := client.Render(context.Background(), input)
		sdkError(t, err, "invalid_input")
		_, err = client.Create(context.Background(), input)
		sdkError(t, err, "invalid_input")
	}

	if calls.Load() != 0 {
		t.Fatalf("invalid nameTag reached the API %d times", calls.Load())
	}
}
