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
// pages with per_page (at most 100) and page, and names the next page in the
// Link header (rel="next"):
// https://docs.github.com/en/rest/using-the-rest-api/using-pagination-in-the-rest-api?apiVersion=2022-11-28
// A rate-limited anonymous request is answered 403 (or 429) with
// x-ratelimit-remaining: 0:
// https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api?apiVersion=2022-11-28
// A repository that was renamed or transferred answers 301 Moved Permanently
// with a Location header pointing at its new address:
// https://docs.github.com/en/rest/using-the-rest-api/best-practices-for-using-the-rest-api?apiVersion=2022-11-28#follow-redirects
// The stand-in refuses a request without the pinned API version and media
// type, and every route, method and query it does not serve.
func releasePagingServer(t *testing.T, secondPageLimited, moved *atomic.Bool, redirected *atomic.Int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" || r.Header.Get("Accept") != "application/vnd.github+json" {
			t.Errorf("release request without the pinned API version and media type")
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
		switch r.URL.Path {
		case "/repos/bromigos-org/echomancer/releases":
			if moved.Load() {
				w.Header().Set("Location", "/repositories/4242/releases?per_page=100&page="+strconv.Itoa(page))
				w.WriteHeader(http.StatusMovedPermanently)
				fmt.Fprint(w, `{"message":"Moved Permanently","url":"/repositories/4242/releases"}`)
				return
			}
			switch {
			case page == 1:
				w.Header().Set("Link", `<https://api.github.com/repos/bromigos-org/echomancer/releases?per_page=100&page=2>; rel="next"`)
				fmt.Fprint(w, `[{"id":402,"tag_name":"v2","draft":false,"prerelease":false}]`)
			case page == 2 && secondPageLimited.Load():
				w.Header().Set("X-RateLimit-Limit", "60")
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", fmt.Sprint(time.Now().Add(time.Hour).Unix()))
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"message":"API rate limit exceeded.","documentation_url":"https://docs.github.com/rest/overview/rate-limits-for-the-rest-api"}`)
			case page == 2:
				w.Header().Set("Link", `<https://api.github.com/repos/bromigos-org/echomancer/releases?per_page=100&page=1>; rel="prev"`)
				fmt.Fprint(w, `[{"id":401,"tag_name":"v1","draft":false,"prerelease":false}]`)
			default:
				fmt.Fprint(w, `[]`)
			}
		case "/repositories/4242/releases":
			// The repository's new home, outside bromigos-org.
			redirected.Add(1)
			fmt.Fprint(w, `[{"id":999,"tag_name":"v9","draft":false,"prerelease":false}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestReleaseWatchFailedLaterPageRecordsNothing(t *testing.T) {
	t.Setenv("DISCORD_RELEASE_WATCH_ENABLED", "true")
	t.Setenv("DISCORD_RELEASE_WATCH_REPOS", "echomancer")
	_, client := releaseWatchRedis(t)
	var limited, moved atomic.Bool
	var redirected atomic.Int32
	limited.Store(true)
	server := releasePagingServer(t, &limited, &moved, &redirected)
	watch := loadReleaseWatch(client, server.Client(), server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if count, err := watch.poll(ctx); err == nil || count != 0 {
		t.Fatalf("poll with a rate-limited second page = %d, %v; want zero and an error", count, err)
	}
	if size, err := client.DBSize(ctx).Result(); err != nil || size != 0 {
		t.Fatalf("a failed second page left %d keys, %v; want nothing recorded", size, err)
	}

	limited.Store(false)
	for i, want := range []int64{2, 0} {
		if count, err := watch.poll(ctx); err != nil || count != want {
			t.Fatalf("poll %d after the limit = %d, %v; want %d", i+1, count, err, want)
		}
	}
}

func TestReleaseWatchRefusesTransferredRepository(t *testing.T) {
	t.Setenv("DISCORD_RELEASE_WATCH_ENABLED", "true")
	t.Setenv("DISCORD_RELEASE_WATCH_REPOS", "echomancer")
	_, client := releaseWatchRedis(t)
	var limited, moved atomic.Bool
	var redirected atomic.Int32
	moved.Store(true)
	server := releasePagingServer(t, &limited, &moved, &redirected)
	watch := loadReleaseWatch(client, server.Client(), server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if count, err := watch.poll(ctx); err == nil || count != 0 {
		t.Fatalf("poll of a moved repository = %d, %v; want zero and an error", count, err)
	}
	if n := redirected.Load(); n != 0 {
		t.Fatalf("watcher followed the redirect %d times; want none", n)
	}
	if size, err := client.DBSize(ctx).Result(); err != nil || size != 0 {
		t.Fatalf("a moved repository left %d keys, %v; want nothing recorded", size, err)
	}
}
