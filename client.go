// Package checkdomainrating provides a Go client for the CheckDomainRating.com API.
//
// Each domain receives an independent 0 to 100 logarithmic rating based on the
// number and authority of unique linking domains, refreshed monthly.
package checkdomainrating

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// Version is the client version sent in the User-Agent header.
	Version = "1.0.0"
	// DefaultBaseURL is the production API base URL.
	DefaultBaseURL = "https://checkdomainrating.com/api/v1"
	// BatchSize is the maximum number of domains accepted in a single request.
	BatchSize = 100
)

// Rating is one entry returned by the ratings endpoint.
type Rating struct {
	Input  string  `json:"input"`
	Domain *string `json:"domain"`
	Rating *int    `json:"rating"`
}

// RatingsResult holds the ratings for a list of domains in the order sent.
type RatingsResult struct {
	GeneratedAt *time.Time `json:"generated_at"`
	Month       string     `json:"month"`
	Ratings     []Rating   `json:"ratings"`
}

// ToMap returns a map of normalised domain to rating pointer.
// Entries that did not name a domain are omitted.
func (r *RatingsResult) ToMap() map[string]*int {
	out := make(map[string]*int, len(r.Ratings))
	for _, row := range r.Ratings {
		if row.Domain != nil {
			out[*row.Domain] = row.Rating
		}
	}
	return out
}

// Get returns the rating for a matching input or normalised domain.
func (r *RatingsResult) Get(domainOrInput string) (*int, bool) {
	wanted := strings.ToLower(strings.TrimSpace(domainOrInput))
	for _, row := range r.Ratings {
		if row.Input == domainOrInput || (row.Domain != nil && *row.Domain == wanted) {
			return row.Rating, true
		}
	}
	return nil, false
}

// RateLimit captures the X-RateLimit-* headers returned for free keys.
type RateLimit struct {
	Limit     int
	Remaining int
	ResetsAt  time.Time
}

// APIError is returned when the API responds with a non-2xx HTTP status.
type APIError struct {
	StatusCode    int
	Code          string
	Message       string
	RetryAfter    int
	RateLimit     *RateLimit
	PartialResult *RatingsResult
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("checkdomainrating: HTTP %d (%s): %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("checkdomainrating: HTTP %d (%s)", e.StatusCode, e.Code)
}

// IsDailyLimitReached reports whether err indicates the free daily quota was used.
func IsDailyLimitReached(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusTooManyRequests && apiErr.Code == "daily_limit_reached"
}

// IsAuthenticationError reports whether err indicates an invalid API key.
func IsAuthenticationError(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusUnauthorized
}

// Option configures a Client.
type Option func(*Client)

// WithBaseURL sets a custom API base URL.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		c.baseURL = strings.TrimRight(baseURL, "/")
	}
}

// WithHTTPClient sets a custom HTTP client.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) {
		if httpClient != nil {
			c.httpClient = httpClient
		}
	}
}

// WithMaxRetries sets how many times transient 429 and 502/503/504 errors are retried.
func WithMaxRetries(n int) Option {
	return func(c *Client) {
		if n >= 0 {
			c.maxRetries = n
		}
	}
}

// Client talks to the CheckDomainRating.com HTTP API.
type Client struct {
	apiKey       string
	baseURL      string
	httpClient   *http.Client
	maxRetries   int
	maxRetryWait time.Duration
	sleep        func(context.Context, time.Duration) error

	mu            sync.RWMutex
	lastRateLimit *RateLimit
}

// NewClient creates a new CheckDomainRating.com API client.
// Create a free API key at https://checkdomainrating.com/account.
func NewClient(apiKey string, opts ...Option) (*Client, error) {
	if strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("checkdomainrating: an API key is required (get a free key at https://checkdomainrating.com/account)")
	}
	c := &Client{
		apiKey:       apiKey,
		baseURL:      DefaultBaseURL,
		httpClient:   &http.Client{Timeout: 30 * time.Second},
		maxRetries:   2,
		maxRetryWait: 60 * time.Second,
		sleep:        sleepContext,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// LastRateLimit returns the rate limit headers from the last ratings call, or nil for licensed keys.
func (c *Client) LastRateLimit() *RateLimit {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.lastRateLimit == nil {
		return nil
	}
	cp := *c.lastRateLimit
	return &cp
}

// Rating returns the 0 to 100 rating for a single domain, URL, or hostname.
func (c *Client) Rating(ctx context.Context, domain string) (*int, error) {
	res, err := c.Rate(ctx, []string{domain})
	if err != nil {
		return nil, err
	}
	if len(res.Ratings) == 0 {
		return nil, nil
	}
	return res.Ratings[0].Rating, nil
}

// Rate fetches ratings for any number of domains, URLs, or hostnames.
// Lists longer than 100 entries are split into batches of 100 automatically.
func (c *Client) Rate(ctx context.Context, domains []string) (*RatingsResult, error) {
	cleaned := cleanEntries(domains)
	if len(cleaned) == 0 {
		return nil, errors.New("checkdomainrating: no domains were given")
	}

	merged := &RatingsResult{Ratings: make([]Rating, 0, len(cleaned))}
	for start := 0; start < len(cleaned); start += BatchSize {
		end := start + BatchSize
		if end > len(cleaned) {
			end = len(cleaned)
		}
		batch := cleaned[start:end]
		var res RatingsResult
		err := c.doJSON(ctx, http.MethodPost, "/ratings", map[string]any{"domains": batch}, &res)
		if err != nil {
			var apiErr *APIError
			if errors.As(err, &apiErr) && len(merged.Ratings) > 0 {
				apiErr.PartialResult = merged
			}
			return nil, err
		}
		if merged.GeneratedAt == nil {
			merged.GeneratedAt = res.GeneratedAt
		}
		if merged.Month == "" {
			merged.Month = res.Month
		}
		merged.Ratings = append(merged.Ratings, res.Ratings...)
	}
	return merged, nil
}

// SplitDomains splits a string of domains separated by newlines, commas, spaces, tabs, or semicolons.
func SplitDomains(input string) []string {
	fields := strings.FieldsFunc(input, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';' || r == ' ' || r == '\t'
	})
	return cleanEntries(fields)
}

func cleanEntries(entries []string) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		t := strings.TrimSpace(e)
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (c *Client) doJSON(ctx context.Context, method, path string, payload any, dest any) error {
	var bodyBytes []byte
	var err error
	if payload != nil {
		bodyBytes, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}

	for attempt := 0; ; attempt++ {
		var bodyReader io.Reader
		if bodyBytes != nil {
			bodyReader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "checkdomainrating-go/"+Version)
		if bodyBytes != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("checkdomainrating: request failed: %w", err)
		}
		raw, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return fmt.Errorf("checkdomainrating: reading response failed: %w", readErr)
		}

		var rl *RateLimit
		if path == "/ratings" {
			rl = parseRateLimit(resp.Header)
			c.mu.Lock()
			c.lastRateLimit = rl
			c.mu.Unlock()
		}

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if err := json.Unmarshal(raw, dest); err != nil {
				return &APIError{
					StatusCode: resp.StatusCode,
					Code:       "invalid_response",
					Message:    "the API returned invalid JSON",
				}
			}
			return nil
		}

		var errBody struct {
			Error      string `json:"error"`
			Message    string `json:"message"`
			RetryAfter int    `json:"retry_after"`
		}
		_ = json.Unmarshal(raw, &errBody)
		code := errBody.Error
		if code == "" {
			code = fmt.Sprintf("http_%d", resp.StatusCode)
		}
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"), errBody.RetryAfter)

		retryable := (resp.StatusCode == http.StatusTooManyRequests && code != "daily_limit_reached") ||
			resp.StatusCode == http.StatusBadGateway ||
			resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusGatewayTimeout

		wait := time.Duration(retryAfter) * time.Second
		if resp.StatusCode != http.StatusTooManyRequests {
			wait = time.Duration(1<<(attempt+1)) * time.Second
		}
		if wait < time.Second {
			wait = time.Second
		}

		if retryable && attempt < c.maxRetries && wait <= c.maxRetryWait {
			if err := c.sleep(ctx, wait); err != nil {
				return err
			}
			continue
		}

		return &APIError{
			StatusCode: resp.StatusCode,
			Code:       code,
			Message:    errBody.Message,
			RetryAfter: retryAfter,
			RateLimit:  rl,
		}
	}
}

func parseRateLimit(h http.Header) *RateLimit {
	limit, err1 := strconv.Atoi(h.Get("X-RateLimit-Limit"))
	remaining, err2 := strconv.Atoi(h.Get("X-RateLimit-Remaining"))
	resetUnix, err3 := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil
	}
	return &RateLimit{
		Limit:     limit,
		Remaining: remaining,
		ResetsAt:  time.Unix(resetUnix, 0).UTC(),
	}
}

func parseRetryAfter(header string, bodyVal int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && n >= 0 {
		return n
	}
	if bodyVal > 0 {
		return bodyVal
	}
	return 1
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
