package render

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

var renderIDPattern = regexp.MustCompile(`^rnd_(?:[0-7][0-9A-HJKMNP-TV-Z]{25}|[a-f0-9]{32})$`)

// Client is safe for concurrent use. It never cancels shared work on the server.
type Client struct {
	baseURL  string
	apiKey   string
	http     *http.Client
	timeout  time.Duration
	sleep    func(context.Context, time.Duration) error
	reporter *reporter
	mu       sync.Mutex
	inflight int
}

func NewClient(config Config) (*Client, error) {
	if config.APIKey == "" || strings.ContainsAny(config.APIKey, "\r\n") {
		return nil, invalidInput("API key is required and cannot contain newlines")
	}
	if config.BaseURL == "" {
		config.BaseURL = DefaultBaseURL
	}
	u, err := url.Parse(config.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, invalidInput("BaseURL must be an HTTP or HTTPS URL without credentials, query, or fragment")
	}
	if config.Timeout < 0 {
		return nil, invalidInput("Timeout must not be negative")
	}
	if config.Timeout == 0 {
		config.Timeout = 120 * time.Second
	}
	transport := http.DefaultClient
	if config.HTTPClient != nil {
		transport = config.HTTPClient
	}
	copied := *transport
	// A render API never needs redirects; do not forward credentials to another host.
	copied.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client := &Client{baseURL: strings.TrimRight(config.BaseURL, "/"), apiKey: config.APIKey, http: &copied, timeout: config.Timeout, sleep: sleep}
	client.reporter = newReporter(client, config)
	return client, nil
}

// Render returns finished images whether the request is cached or needs GPU work.
// The operation timeout covers submission, retries, and polling together.
func (c *Client) Render(ctx context.Context, input RenderRequest, options ...SubmitOptions) (images Images, err error) {
	views := input.Views
	if len(views) == 0 {
		views = []View{Preview, Front, Back}
	}
	ctx, done := c.observe(ctx, "render", len(views))
	defer func() { done(err) }()
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	result, key, err := c.submit(ctx, input, true, options)
	if err != nil {
		return nil, enrich(err, "", key)
	}
	images, err = c.poll(ctx, result)
	if err != nil {
		return nil, enrich(err, result.ID, key)
	}
	for _, view := range views {
		if _, ok := images[view]; !ok {
			failure := invalidResponse("Completed render is missing " + string(view))
			failure.RequestID = result.RequestID
			return nil, enrich(failure, result.ID, key)
		}
	}
	return images, nil
}

// Create submits a render without waiting for it to finish.
func (c *Client) Create(ctx context.Context, input RenderRequest, options ...SubmitOptions) (render *Render, err error) {
	ctx, done := c.observe(ctx, "create", 0)
	defer func() { done(err) }()
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	render, key, err := c.submit(ctx, input, false, options)
	return render, enrich(err, "", key)
}

// Get retrieves the current render state.
func (c *Client) Get(ctx context.Context, id string, options ...GetOptions) (render *Render, err error) {
	ctx, done := c.observe(ctx, "get", 0)
	defer func() { done(err) }()
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if len(options) > 1 {
		return nil, enrich(invalidInput("Provide at most one GetOptions value"), id, "")
	}
	links := len(options) == 1 && options[0].Links
	render, err = c.getWith(ctx, id, links)
	return render, enrich(err, id, "")
}

// Delete ends the render's retention now, after you saved its images. Later reads
// fail with ErrRenderExpired. Deleting a deleted render succeeds again.
func (c *Client) Delete(ctx context.Context, id string) (err error) {
	ctx, done := c.observe(ctx, "delete", 0)
	defer func() { done(err) }()
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if !renderIDPattern.MatchString(id) {
		return enrich(invalidInput("Invalid render ID"), id, "")
	}
	if current := callFrom(ctx); current != nil {
		current.mu.Lock()
		current.renderID = id
		current.mu.Unlock()
	}
	_, err = c.request(ctx, http.MethodDelete, "/v1/renders/"+id, nil, nil)
	return enrich(err, id, "")
}

// Wait resumes a render and returns its images when complete.
func (c *Client) Wait(ctx context.Context, id string) (images Images, err error) {
	ctx, done := c.observe(ctx, "wait", 0)
	defer func() { done(err) }()
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	result, err := c.get(ctx, id)
	if err != nil {
		return nil, enrich(err, id, "")
	}
	images, err = c.poll(ctx, result)
	return images, enrich(err, id, "")
}

func (c *Client) submit(ctx context.Context, input RenderRequest, wait bool, options []SubmitOptions) (*Render, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", contextError(err)
	}
	if err := validateInput(input); err != nil {
		return nil, "", err
	}
	if len(options) > 1 {
		return nil, "", invalidInput("Provide at most one SubmitOptions value")
	}
	key, links := "", false
	if len(options) == 1 {
		key, links = options[0].IdempotencyKey, options[0].Links
	}
	if key == "" {
		var entropy [16]byte
		if _, err := rand.Read(entropy[:]); err != nil {
			return nil, "", &Error{Code: "random_error", Detail: "Cannot generate idempotency key", cause: err}
		}
		key = hex.EncodeToString(entropy[:])
	}
	if len(key) > 128 || strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) >= 0 {
		return nil, key, invalidInput("IdempotencyKey must contain 1 to 128 printable ASCII characters without spaces")
	}
	body, err := json.Marshal(input)
	if err != nil {
		return nil, key, err
	}
	headers := http.Header{"Idempotency-Key": {key}}
	if value := prefer(wait, links); value != "" {
		headers.Set("Prefer", value)
	}
	result, err := c.request(ctx, http.MethodPost, "/v1/renders", body, headers)
	return result, key, err
}

func (c *Client) get(ctx context.Context, id string) (*Render, error) {
	return c.getWith(ctx, id, false)
}

func (c *Client) getWith(ctx context.Context, id string, links bool) (*Render, error) {
	if !renderIDPattern.MatchString(id) {
		return nil, invalidInput("Invalid render ID")
	}
	var headers http.Header
	if links {
		headers = http.Header{"Prefer": {prefer(false, true)}}
	}
	result, err := c.request(ctx, http.MethodGet, "/v1/renders/"+id, nil, headers)
	if err == nil && result.ID != id {
		return nil, invalidResponse("Response render ID does not match the request")
	}
	return result, err
}

func (c *Client) poll(ctx context.Context, result *Render) (Images, error) {
	interval := 500 * time.Millisecond
	current := callFrom(ctx)
	for {
		if err := ctx.Err(); err != nil {
			failure := contextError(err)
			failure.RequestID = result.RequestID
			return nil, failure
		}
		switch result.Status {
		case "completed":
			return result.Images, nil
		case "failed":
			return nil, &Error{Code: result.Error.Code, Detail: result.Error.Detail, RenderID: result.ID, RequestID: result.RequestID}
		}
		waited := time.Now()
		err := c.sleep(ctx, interval)
		if current != nil {
			current.add(&current.pollWaitMs, time.Since(waited))
		}
		if err != nil {
			failure := contextError(err)
			failure.RequestID = result.RequestID
			return nil, failure
		}
		if current != nil {
			current.mu.Lock()
			current.polls++
			current.mu.Unlock()
		}
		next, err := c.get(ctx, result.ID)
		if err != nil {
			return nil, err
		}
		result = next
		interval = min(2*time.Second, interval*3/2)
	}
}

func validateInput(input RenderRequest) error {
	if input.InspectURL == "" || len([]rune(input.InspectURL)) > 32768 {
		return invalidInput("InspectURL must contain 1 to 32768 characters")
	}
	if input.Format != "" && input.Format != PNG && input.Format != WebP {
		return invalidInput("Format must be png or webp")
	}
	if input.Appearance != "" && input.Appearance != AppearanceDefault && input.Appearance != AppearancePattern {
		return invalidInput("Appearance must be default or pattern")
	}
	if input.Framing != "" && input.Framing != FramingAuto && input.Framing != FramingCharm && input.Framing != FramingStandard {
		return invalidInput("Framing must be auto, charm or standard")
	}
	if input.NameTag != nil && !input.NameTag.valid() {
		return invalidInput("NameTag must contain 1 to 20 characters on one line")
	}
	if input.StatTrak != nil && (*input.StatTrak < 0 || *input.StatTrak > 999999) {
		return invalidInput("StatTrak must be an integer from 0 to 999999")
	}
	if input.Retention != nil && !input.Retention.valid() {
		return invalidInput("Retention must be whole seconds from one hour to 30 days")
	}
	seen := make(map[View]bool)
	for _, view := range input.Views {
		if !validView(view) || seen[view] {
			return invalidInput("Views must contain unique preview, front, or back values")
		}
		seen[view] = true
	}
	return nil
}

// prefer composes the Prefer header, for example "wait=10, links".
func prefer(wait, links bool) string {
	var values []string
	if wait {
		values = append(values, "wait=10")
	}
	if links {
		values = append(values, "links")
	}
	return strings.Join(values, ", ")
}

func validView(view View) bool { return view == Preview || view == Front || view == Back }

func validateRender(result *Render) error {
	if !renderIDPattern.MatchString(result.ID) {
		return invalidResponse("Response has an invalid render ID")
	}
	switch result.Status {
	case "queued", "rendering", "processing", "completed":
	case "failed":
		if result.Error == nil || result.Error.Code == "" {
			return invalidResponse("Failed render has no error")
		}
	default:
		return invalidResponse("Response has an invalid render status")
	}
	if result.Status == "completed" && len(result.Images) == 0 {
		return invalidResponse("Completed render has no images")
	}
	for view, imageURL := range result.Images {
		if !validURL(view, imageURL) {
			return invalidResponse(fmt.Sprintf("Response has an invalid %s image URL", view))
		}
	}
	for view, link := range result.Links {
		if !validURL(view, link) {
			return invalidResponse(fmt.Sprintf("Response has an invalid %s link", view))
		}
	}
	return nil
}

func validURL(view View, value string) bool {
	u, err := url.Parse(value)
	return validView(view) && err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http")
}

func invalidInput(detail string) *Error    { return &Error{Code: "invalid_input", Detail: detail} }
func invalidResponse(detail string) *Error { return &Error{Code: "invalid_response", Detail: detail} }
func contextError(err error) *Error {
	code, detail := "canceled", "Caller stopped waiting; shared server work is not canceled"
	if errors.Is(err, context.DeadlineExceeded) {
		code, detail = "wait_timeout", "Deadline exceeded; resume with Wait when RenderID is available, or retry with the same idempotency key"
	}
	return &Error{Code: code, Detail: detail, cause: err}
}
func enrich(err error, id, key string) error {
	if err == nil {
		return nil
	}
	var e *Error
	if !errors.As(err, &e) {
		e = &Error{Code: "client_error", Detail: err.Error(), cause: err}
	}
	copied := *e
	if copied.RenderID == "" {
		copied.RenderID = id
	}
	if copied.IdempotencyKey == "" {
		copied.IdempotencyKey = key
	}
	return &copied
}
func sleep(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ctx.Err()
	}
}
