package run

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
)

const announcementTestChannel = "123456789012345678"

func TestReleaseAnnouncementPostsOnce(t *testing.T) {
	t.Setenv("DISCORD_RELEASE_WATCH_ENABLED", "true")
	t.Setenv("DISCORD_RELEASE_WATCH_REPOS", "echomancer")
	t.Setenv("DISCORD_RELEASE_WATCH_CHANNEL_ID", announcementTestChannel)
	_, db := releaseWatchRedis(t)
	github := releaseAnnouncementFeed(t)
	posts := 0
	discord := releaseAnnouncementSession(t, func(req *http.Request) (*http.Response, error) {
		var message discordgo.MessageSend
		if req.Method != http.MethodPost || req.URL.Host != "discord.com" ||
			req.URL.Path != "/api/v9/channels/"+announcementTestChannel+"/messages" ||
			req.Header.Get("Content-Type") != "application/json" {
			return nil, errors.New("unexpected Discord request")
		}
		decoder := json.NewDecoder(req.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&message); err != nil {
			return nil, err
		}
		if message.Content == "" || len(message.Content) > 2000 {
			return nil, errors.New("invalid Discord message content")
		}
		for _, want := range []string{"v2.0.0", "Faster search", "https://github.com/bromigos-org/echomancer/releases/tag/v2.0.0"} {
			if !strings.Contains(message.Content, want) {
				t.Errorf("announcement lacks %q: %q", want, message.Content)
			}
		}
		if len(message.Content) > 600 {
			t.Errorf("announcement is too long: %d bytes", len(message.Content))
		}
		mentions := message.AllowedMentions
		if mentions == nil || mentions.Parse == nil || len(mentions.Parse)+len(mentions.Roles)+len(mentions.Users) != 0 || mentions.RepliedUser {
			t.Errorf("announcement does not disable all mentions: %#v", mentions)
		}
		posts++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(
			`{"id":"123456789012345679","channel_id":"123456789012345678","type":0}`))}, nil
	})
	watch := loadReleaseWatch(db, github.Client(), github.URL)
	watch.configureAnnouncements(discord)
	for range 2 {
		if _, err := watch.poll(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	restarted := loadReleaseWatch(db, github.Client(), github.URL)
	restarted.configureAnnouncements(discord)
	if _, err := restarted.poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if posts != 1 {
		t.Fatalf("Discord received %d announcements, want 1", posts)
	}
}

func TestReleaseAnnouncementDisabled(t *testing.T) {
	t.Setenv("DISCORD_RELEASE_WATCH_ENABLED", "false")
	t.Setenv("DISCORD_RELEASE_WATCH_CHANNEL_ID", announcementTestChannel)
	_, db := releaseWatchRedis(t)
	discord := releaseAnnouncementSession(t, func(*http.Request) (*http.Response, error) {
		t.Error("disabled watcher tried to post")
		return nil, errors.New("unexpected request")
	})
	watch := loadReleaseWatch(db, nil, "")
	watch.configureAnnouncements(discord)
	watch.run(context.Background())
}

// GitHub REST List releases, API 2022-11-28. This local feed follows the
// response shape at https://docs.github.com/en/rest/releases/releases#list-releases
// (access attempt returned HTTP 403 on 2026-12-17).
func releaseAnnouncementFeed(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/repos/bromigos-org/echomancer/releases" ||
			r.URL.RawQuery != "per_page=100&page=1" || r.Header.Get("Authorization") != "" ||
			r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" {
			t.Errorf("unexpected GitHub request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		release := map[string]any{"id": 202, "tag_name": "v2.0.0", "draft": false, "prerelease": false,
			"html_url": "https://github.com/bromigos-org/echomancer/releases/tag/v2.0.0",
			"body":     "Faster search @everyone @here <@123456789012345680> <@&123456789012345681> " + strings.Repeat("extra detail ", 200)}
		if err := json.NewEncoder(w).Encode([]any{release}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

type releaseAnnouncementTransport func(*http.Request) (*http.Response, error)

func (f releaseAnnouncementTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// Discord API v9 Create Message (access attempt returned HTTP 403 on 2026-12-17).
// https://discord.com/developers/docs/resources/message#create-message
// The real SDK serializes the request. This transport only models the chosen
// channel with Send Messages granted. The test handler validates the request.
func releaseAnnouncementSession(t *testing.T, transport releaseAnnouncementTransport) *discordgo.Session {
	t.Helper()
	session, err := discordgo.New("")
	if err != nil {
		t.Fatalf("create Discord session: %v", err)
	}
	session.Client = &http.Client{Transport: transport}
	return session
}
