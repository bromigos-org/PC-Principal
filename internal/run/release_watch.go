package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	releaseAPI       = "https://api.github.com"
	releaseSeenKey   = "discord:releases:seen:bromigos-org/"
	releasePollEvery = 15 * time.Minute
)

var releaseRepoName = regexp.MustCompile(`^[a-z0-9_.-]+$`)

type releaseWatch struct {
	enabled bool
	repos   []string
	redis   *redis.Client
	http    *http.Client
	api     string
}

func loadReleaseWatch(client *redis.Client, httpClient *http.Client, api string) releaseWatch {
	watch := releaseWatch{
		enabled: strings.EqualFold(strings.TrimSpace(os.Getenv("DISCORD_RELEASE_WATCH_ENABLED")), "true"),
		redis:   client,
		api:     api,
	}
	if httpClient != nil {
		// GitHub answers a renamed or transferred repository with a 301 to its
		// new address, which may be outside bromigos-org. Never follow it: the
		// read fails and records nothing under the old name.
		noRedirects := *httpClient
		noRedirects.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		watch.http = &noRedirects
	}
	if !watch.enabled {
		return watch
	}
	names := strings.TrimSpace(os.Getenv("DISCORD_RELEASE_WATCH_REPOS"))
	if names == "" {
		names = "bromigos,echomancer"
	}
	seen := make(map[string]bool)
	for _, name := range strings.Split(names, ",") {
		repo := strings.ToLower(strings.TrimSpace(name))
		if !releaseRepoName.MatchString(repo) || repo == "." || repo == ".." {
			log.Printf("Discord release watcher: ignoring invalid repository name %q", name)
			continue
		}
		if !seen[repo] {
			watch.repos = append(watch.repos, repo)
			seen[repo] = true
		}
	}
	return watch
}

func (w releaseWatch) run(ctx context.Context) {
	if !w.enabled || len(w.repos) == 0 {
		return
	}
	if w.redis == nil {
		log.Print("Discord release watcher needs DRAGONFLY_ADDR")
		return
	}
	ticker := time.NewTicker(releasePollEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		count, err := w.poll(ctx)
		if count > 0 {
			log.Printf("Discord release watcher observed %d new releases", count)
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("Discord release watcher: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w releaseWatch) poll(ctx context.Context) (int64, error) {
	var total int64
	var failures []error
	for _, repo := range w.repos {
		count, err := w.pollRepo(ctx, repo)
		total += count
		if err != nil {
			failures = append(failures, fmt.Errorf("bromigos-org/%s: %w", repo, err))
		}
	}
	return total, errors.Join(failures...)
}

func (w releaseWatch) pollRepo(ctx context.Context, repo string) (int64, error) {
	// Read every page before recording anything, so a failed later page
	// leaves the project's seen set as it was.
	var ids []any
	for page := 1; ; page++ {
		pageIDs, more, err := w.readPage(ctx, repo, page)
		if err != nil {
			return 0, err
		}
		for _, id := range pageIDs {
			ids = append(ids, id)
		}
		if !more {
			break
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	// SADD records the IDs and reports how many it had not seen, atomically.
	added, err := w.redis.SAdd(ctx, releaseSeenKey+repo, ids...).Result()
	if err != nil {
		return 0, fmt.Errorf("record seen releases: %w", err)
	}
	return added, nil
}

func (w releaseWatch) readPage(ctx context.Context, repo string, page int) ([]string, bool, error) {
	endpoint := fmt.Sprintf("%s/repos/bromigos-org/%s/releases?per_page=100&page=%d", w.api, repo, page)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := w.http.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("list releases: GitHub returned HTTP %d", resp.StatusCode)
	}
	var releases []struct {
		ID    int64 `json:"id"`
		Draft bool  `json:"draft"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, false, fmt.Errorf("decode releases: %w", err)
	}
	ids := make([]string, 0, len(releases))
	for _, release := range releases {
		if release.ID <= 0 {
			return nil, false, errors.New("GitHub release is missing a valid ID")
		}
		if !release.Draft {
			ids = append(ids, strconv.FormatInt(release.ID, 10))
		}
	}
	// GitHub lists releases with numbered pages. Keep requests on the
	// configured API origin and use the Link header to tell when to stop.
	return ids, strings.Contains(resp.Header.Get("Link"), `rel="next"`), nil
}
