package run

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestReleaseWatchReadsProjects(t *testing.T) {
	t.Setenv("DISCORD_RELEASE_WATCH_ENABLED", "true")
	t.Setenv("DISCORD_RELEASE_WATCH_REPOS", "")
	_, client := releaseWatchRedis(t)
	server, _ := releaseWatchServer(t)
	watch := loadReleaseWatch(client, server.Client(), server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	count, err := watch.poll(ctx)
	if err != nil || count != 102 {
		t.Fatalf("first poll = %d new releases, %v; want 102 across both projects and pages", count, err)
	}
	bromigosIDs := []string{"11"}
	for id := 12; id <= 111; id++ {
		bromigosIDs = append(bromigosIDs, strconv.Itoa(id))
	}
	slices.Sort(bromigosIDs)
	for repo, want := range map[string][]string{"bromigos": bromigosIDs, "echomancer": {"201"}} {
		got, err := client.SMembers(ctx, "discord:releases:seen:bromigos-org/"+repo).Result()
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("%s seen = %v, %v; want %v", repo, got, err, want)
		}
	}
}

func TestReleaseWatchRemembersAcrossRestart(t *testing.T) {
	t.Setenv("DISCORD_RELEASE_WATCH_ENABLED", "true")
	t.Setenv("DISCORD_RELEASE_WATCH_REPOS", "ECHOMANCER")
	db, client := releaseWatchRedis(t)
	server, updated := releaseWatchServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	watch := loadReleaseWatch(client, server.Client(), server.URL)

	for i, want := range []int64{1, 1, 0} {
		if i == 1 {
			updated.Store(true)
		}
		count, err := watch.poll(ctx)
		if err != nil || count != want {
			t.Fatalf("poll %d = %d, %v; want %d new releases", i+1, count, err, want)
		}
	}

	// A fresh Redis connection and watcher have only the server's persisted
	// set to go on. Advance time to check the set does not age out.
	_ = client.Close()
	db.FastForward(365 * 24 * time.Hour)
	reconnected := redis.NewClient(&redis.Options{Addr: db.Addr()})
	t.Cleanup(func() { _ = reconnected.Close() })
	restarted := loadReleaseWatch(reconnected, server.Client(), server.URL)
	if count, err := restarted.poll(ctx); err != nil || count != 0 {
		t.Fatalf("poll after restart = %d, %v; want zero new releases", count, err)
	}
}

func TestReleaseWatchDisabled(t *testing.T) {
	_, client := releaseWatchRedis(t)
	for _, setting := range []string{"", "false"} {
		t.Run("setting="+setting, func(t *testing.T) {
			t.Setenv("DISCORD_RELEASE_WATCH_ENABLED", setting)
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				http.NotFound(w, r)
			}))
			defer server.Close()
			watch := loadReleaseWatch(client, server.Client(), server.URL)
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()

			watch.run(ctx)
			if requests.Load() != 0 {
				t.Fatal("disabled watcher contacted GitHub")
			}
			if size, err := client.DBSize(context.Background()).Result(); err != nil || size != 0 {
				t.Fatalf("disabled watcher left %d keys, Redis error %v", size, err)
			}
		})
	}
}

func releaseWatchRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	// SADD ignores duplicate members and returns the number added, including
	// zero for a duplicate. It refuses keys of another type.
	// https://redis.io/docs/latest/commands/sadd/
	db := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: db.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return db, client
}

// GitHub REST List releases, API version 2022-11-28.
// https://docs.github.com/en/rest/releases/releases?apiVersion=2022-11-28#list-releases
// Reference URL checked 2026-12-17 (network denied access to the page).
// Models the anonymous public GET with a paginated array of release objects.
// Other routes and methods are refused. The fixture exposes no draft releases.
func releaseWatchServer(t *testing.T) (*httptest.Server, *atomic.Bool) {
	t.Helper()
	var updated atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet || r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" ||
			r.Header.Get("Accept") != "application/vnd.github+json" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected request to the anonymous GitHub releases endpoint")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
			return
		}
		page := r.URL.Query().Get("page")
		if r.URL.Query().Get("per_page") != "100" {
			t.Error("unexpected page size")
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"message":"Validation Failed"}`)
			return
		}
		switch {
		case r.URL.Path == "/repos/bromigos-org/bromigos/releases" && page == "1":
			w.Header().Set("Link", `<https://api.github.com/repos/bromigos-org/bromigos/releases?page=2&per_page=100>; rel="next", <https://api.github.com/repos/bromigos-org/bromigos/releases?page=2&per_page=100>; rel="last"`)
			releases := make([]map[string]any, 0, 100)
			for id := 111; id >= 12; id-- {
				releases = append(releases, map[string]any{
					"id": id, "tag_name": fmt.Sprintf("v%d", id-10),
					"draft": false, "prerelease": id == 111,
				})
			}
			if err := json.NewEncoder(w).Encode(releases); err != nil {
				t.Error(err)
			}
		case r.URL.Path == "/repos/bromigos-org/bromigos/releases" && page == "2":
			w.Header().Set("Link", `<https://api.github.com/repos/bromigos-org/bromigos/releases?page=1&per_page=100>; rel="prev"`)
			fmt.Fprint(w, `[{"id":11,"tag_name":"v1","draft":false,"prerelease":false}]`)
		case r.URL.Path == "/repos/bromigos-org/echomancer/releases" && page == "1":
			if updated.Load() {
				fmt.Fprint(w, `[{"id":202,"tag_name":"v2","draft":false,"prerelease":false},{"id":201,"tag_name":"v1","draft":false,"prerelease":false}]`)
			} else {
				fmt.Fprint(w, `[{"id":201,"tag_name":"v1","draft":false,"prerelease":false}]`)
			}
		default:
			t.Errorf("unexpected release request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"message":"Not Found"}`)
		}
	}))
	t.Cleanup(server.Close)
	return server, &updated
}
