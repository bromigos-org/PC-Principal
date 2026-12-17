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
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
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
	discord *discordgo.Session
	channel string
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
	var releases []watchedRelease
	for page := 1; ; page++ {
		pageReleases, more, err := w.readPage(ctx, repo, page)
		if err != nil {
			return 0, err
		}
		releases = append(releases, pageReleases...)
		if !more {
			break
		}
	}
	if len(releases) == 0 {
		return 0, nil
	}
	if w.discord != nil && w.channel != "" {
		return w.announce(ctx, repo, releases)
	}
	ids := make([]any, 0, len(releases))
	for _, release := range releases {
		ids = append(ids, strconv.FormatInt(release.ID, 10))
	}
	// SADD records the IDs and reports how many it had not seen, atomically.
	added, err := w.redis.SAdd(ctx, releaseSeenKey+repo, ids...).Result()
	if err != nil {
		return 0, fmt.Errorf("record seen releases: %w", err)
	}
	return added, nil
}

func (w releaseWatch) readPage(ctx context.Context, repo string, page int) ([]watchedRelease, bool, error) {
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
	var releases []watchedRelease
	if err := json.NewDecoder(resp.Body).Decode(&releases); err != nil {
		return nil, false, fmt.Errorf("decode releases: %w", err)
	}
	published := releases[:0]
	for _, release := range releases {
		if release.ID <= 0 {
			return nil, false, errors.New("GitHub release is missing a valid ID")
		}
		if !release.Draft {
			published = append(published, release)
		}
	}
	// GitHub lists releases with numbered pages. Keep requests on the
	// configured API origin and use the Link header to tell when to stop.
	return published, strings.Contains(resp.Header.Get("Link"), `rel="next"`), nil
}

type watchedRelease struct {
	ID    int64  `json:"id"`
	Draft bool   `json:"draft"`
	Tag   string `json:"tag_name"`
	Body  string `json:"body"`
	URL   string `json:"html_url"`
}

func (w *releaseWatch) configureAnnouncements(session *discordgo.Session) {
	w.discord = session
	w.channel = strings.TrimSpace(os.Getenv("DISCORD_RELEASE_WATCH_CHANNEL_ID"))
}

func (w releaseWatch) announce(ctx context.Context, repo string, releases []watchedRelease) (int64, error) {
	key := releaseSeenKey + repo
	var posted int64
	var failures []error
	for _, release := range releases {
		id := strconv.FormatInt(release.ID, 10)
		// Claim the release before sending so concurrent polls cannot both post it.
		added, err := w.redis.SAdd(ctx, key, id).Result()
		if err != nil {
			return posted, errors.Join(append(failures, fmt.Errorf("record seen release %s: %w", id, err))...)
		}
		if added == 0 {
			continue
		}
		err = w.postRelease(ctx, repo, release)
		if err == nil {
			posted++
			continue
		}
		failures = append(failures, fmt.Errorf("post release %s: %w", id, err))
		// Retry a rejected request on the next poll. Keep the claim after
		// uncertain delivery to avoid a second announcement.
		var rejected *discordgo.RESTError
		var rateLimited *discordgo.RateLimitError
		if errors.As(err, &rateLimited) || (errors.As(err, &rejected) && rejected.Response.StatusCode >= 400 &&
			rejected.Response.StatusCode < 500 && rejected.Response.StatusCode != http.StatusRequestTimeout) {
			if err := w.redis.SRem(ctx, key, id).Err(); err != nil {
				failures = append(failures, fmt.Errorf("release announcement claim %s: %w", id, err))
			}
		}
	}
	return posted, errors.Join(failures...)
}

func (w releaseWatch) postRelease(ctx context.Context, repo string, release watchedRelease) error {
	highlights := strings.Join(strings.Fields(release.Body), " ")
	if highlights == "" {
		highlights = "No release notes provided."
	}
	message := &discordgo.MessageSend{
		Content: fmt.Sprintf("**%s %s**\n%s\n<%s>", repo, shortReleaseText(release.Tag, 160),
			shortReleaseText(highlights, 350), release.URL),
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := w.discord.ChannelMessageSendComplex(w.channel, message, discordgo.WithContext(ctx),
		discordgo.WithRestRetries(0), discordgo.WithRetryOnRatelimit(false))
	return err
}

func shortReleaseText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit - 3
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "..."
}
