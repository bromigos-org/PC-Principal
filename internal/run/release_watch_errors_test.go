package run

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// GitHub REST List releases, API version 2022-11-28, read 2026-12-17:
// GET https://api.github.com/repos/{owner}/{repo}/releases
// https://docs.github.com/en/rest/releases/releases?apiVersion=2022-11-28#list-releases
// takes per_page (at most 100) and page (default 1) and answers 200 with a
// JSON array (empty past the last page) or "404 Not Found" for a repository
// that does not exist or is not public.
// API versions (https://docs.github.com/en/rest/about-the-rest-api/api-versions,
// read 2026-12-17): a request names its version in X-GitHub-Api-Version and an
// unsupported version is refused with 400; the docs ask callers to send
// Accept: application/vnd.github+json. The watcher pins both, so the stand-in
// refuses a request without them, as release_watch_test.go does.
// Rate limits for anonymous requests:
// https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api?apiVersion=2022-11-28
// answer 403 (or 429) with x-ratelimit-remaining: 0 and a JSON message.
// The stand-in refuses every other route, method and query.
func releaseErrorServer(t *testing.T, limited *atomic.Bool) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" || r.Header.Get("Accept") != "application/vnd.github+json" {
			t.Errorf("release request without the pinned API version and media type: %q, %q",
				r.Header.Get("X-GitHub-Api-Version"), r.Header.Get("Accept"))
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"message":"Unsupported 'X-GitHub-Api-Version' header"}`)
			return
		}
		q := r.URL.Query()
		page, err := strconv.Atoi(q.Get("page"))
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" ||
			q.Get("per_page") != "100" || err != nil || page < 1 {
			t.Errorf("unexpected release request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
			return
		}
		if limited != nil && limited.Load() {
			w.Header().Set("X-RateLimit-Limit", "60")
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", fmt.Sprint(time.Now().Add(time.Hour).Unix()))
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"message":"API rate limit exceeded.","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api"}`)
			return
		}
		switch r.URL.Path {
		case "/repos/bromigos-org/echomancer/releases":
			if page > 1 {
				fmt.Fprint(w, `[]`)
				return
			}
			fmt.Fprint(w, `[{"id":301,"tag_name":"v1","draft":false,"prerelease":false}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found","documentation_url":"https://docs.github.com/rest/releases/releases#list-releases"}`)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestReleaseWatchMissingProject(t *testing.T) {
	t.Setenv("DISCORD_RELEASE_WATCH_ENABLED", "true")
	t.Setenv("DISCORD_RELEASE_WATCH_REPOS", "gone,echomancer")
	_, client := releaseWatchRedis(t)
	server := releaseErrorServer(t, nil)
	watch := loadReleaseWatch(client, server.Client(), server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	count, err := watch.poll(ctx)
	if err == nil || count != 1 {
		t.Fatalf("poll = %d, %v; want 1 new release and an error for the missing project", count, err)
	}
	if exists, err := client.Exists(ctx, releaseSeenKey+"gone").Result(); err != nil || exists != 0 {
		t.Fatalf("missing project left a seen set (%d), %v", exists, err)
	}
	if got, err := client.SMembers(ctx, releaseSeenKey+"echomancer").Result(); err != nil || len(got) != 1 || got[0] != "301" {
		t.Fatalf("echomancer seen = %v, %v; want [301]", got, err)
	}
}

func TestReleaseWatchRateLimited(t *testing.T) {
	t.Setenv("DISCORD_RELEASE_WATCH_ENABLED", "true")
	t.Setenv("DISCORD_RELEASE_WATCH_REPOS", "echomancer")
	_, client := releaseWatchRedis(t)
	var limited atomic.Bool
	limited.Store(true)
	server := releaseErrorServer(t, &limited)
	watch := loadReleaseWatch(client, server.Client(), server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if count, err := watch.poll(ctx); err == nil || count != 0 {
		t.Fatalf("rate-limited poll = %d, %v; want zero and an error", count, err)
	}
	if size, err := client.DBSize(ctx).Result(); err != nil || size != 0 {
		t.Fatalf("rate-limited poll left %d keys, %v", size, err)
	}

	limited.Store(false)
	for i, want := range []int64{1, 0} {
		if count, err := watch.poll(ctx); err != nil || count != want {
			t.Fatalf("poll %d after the limit = %d, %v; want %d", i+1, count, err, want)
		}
	}
}
