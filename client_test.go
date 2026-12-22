package checkdomainrating

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRateAndBatching(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer cdr_test" {
			t.Fatalf("unexpected auth header: %q", r.Header.Get("Authorization"))
		}
		var req struct {
			Domains []string `json:"domains"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("X-RateLimit-Limit", "25")
		w.Header().Set("X-RateLimit-Remaining", "24")
		w.Header().Set("X-RateLimit-Reset", "1800000000")

		rows := make([]map[string]any, 0, len(req.Domains))
		for i, d := range req.Domains {
			rows = append(rows, map[string]any{
				"input":  d,
				"domain": d,
				"rating": (i + 1) % 100,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"generated_at": "2026-12-22T00:00:00Z",
			"month":        "2026-12",
			"ratings":      rows,
		})
	}))
	defer srv.Close()

	client, err := NewClient("cdr_test", WithBaseURL(srv.URL))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	domains := make([]string, 105)
	for i := range domains {
		domains[i] = "example.com"
	}

	res, err := client.Rate(context.Background(), domains)
	if err != nil {
		t.Fatalf("Rate: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 batches, got %d", calls)
	}
	if len(res.Ratings) != 105 {
		t.Fatalf("expected 105 ratings, got %d", len(res.Ratings))
	}
	if res.Month != "2026-12" {
		t.Fatalf("unexpected month: %q", res.Month)
	}
	rl := client.LastRateLimit()
	if rl == nil || rl.Remaining != 24 || rl.Limit != 25 {
		t.Fatalf("unexpected rate limit: %+v", rl)
	}
}

func TestDailyLimitReached(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error":   "daily_limit_reached",
			"message": "Daily limit reached",
		})
	}))
	defer srv.Close()

	client, _ := NewClient("cdr_test", WithBaseURL(srv.URL))
	_, err := client.Rating(context.Background(), "example.com")
	if !IsDailyLimitReached(err) {
		t.Fatalf("expected daily limit error, got %v", err)
	}
}

func TestTransientRetry(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"month": "2026-12",
			"ratings": []map[string]any{
				{"input": "example.com", "domain": "example.com", "rating": 72},
			},
		})
	}))
	defer srv.Close()

	client, _ := NewClient("cdr_test", WithBaseURL(srv.URL), WithMaxRetries(2))
	client.sleep = func(context.Context, time.Duration) error { return nil }

	rating, err := client.Rating(context.Background(), "example.com")
	if err != nil {
		t.Fatalf("Rating: %v", err)
	}
	if rating == nil || *rating != 72 {
		t.Fatalf("expected 72, got %v", rating)
	}
	if calls != 2 {
		t.Fatalf("expected 2 attempts, got %d", calls)
	}
}

func TestSplitDomains(t *testing.T) {
	got := SplitDomains("example.com, example.org\nexample.net;foo.test\tbar.test")
	if len(got) != 5 {
		t.Fatalf("expected 5 domains, got %d: %v", len(got), got)
	}
}
