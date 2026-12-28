package commands

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
)

// Regression tests for PC-Principal#98: the guard decides on what Discord
// says now, for both the requester and the bot, and never on the session's
// cached gateway state (discordgo's State, which holds channel overwrites as
// they were when the last gateway event arrived). They drive guardedThreadHistory
// against privateThreadDiscord, the REST stand-in in thread_history_guard_test.go,
// whose citations of Discord's documented answers are there; these tests add
// no fake behaviour of their own.

// liveAccessReads are the permission reads the guard makes, in order, for the
// invited requester of a private thread, before the history read.
var liveAccessReads = []string{
	"GET /channels/" + fakeThreadID,
	"GET /channels/" + fakeParentID,
	"GET /guilds/" + fakeGuildID,
	"GET /guilds/" + fakeGuildID + "/members/" + fakeRequesterID,
	"GET /channels/" + fakeThreadID + "/thread-members/" + fakeRequesterID,
}

// cacheThread fills the session's State as a gateway would have: the guild
// with @everyone's permissions, the parent channel with the given overwrites,
// the private thread, and both members. The guard must not read any of it.
func cacheThread(t *testing.T, s *discordgo.Session, everyone int64, overwrites []*discordgo.PermissionOverwrite) {
	t.Helper()
	if !s.StateEnabled {
		t.Fatal("expected discordgo.New to enable the state cache")
	}
	guild := &discordgo.Guild{
		ID: fakeGuildID, Name: "Bromigos", OwnerID: fakeOwnerID,
		Roles: []*discordgo.Role{{ID: fakeGuildID, Name: "@everyone", Permissions: everyone}},
	}
	if err := s.State.GuildAdd(guild); err != nil {
		t.Fatalf("cache guild: %v", err)
	}
	parent := &discordgo.Channel{ID: fakeParentID, GuildID: fakeGuildID, Type: discordgo.ChannelTypeGuildText, Name: "general", PermissionOverwrites: overwrites}
	thread := &discordgo.Channel{ID: fakeThreadID, GuildID: fakeGuildID, ParentID: fakeParentID, Type: discordgo.ChannelTypeGuildPrivateThread, Name: "secret"}
	for _, channel := range []*discordgo.Channel{parent, thread} {
		if err := s.State.ChannelAdd(channel); err != nil {
			t.Fatalf("cache channel %s: %v", channel.ID, err)
		}
	}
	for _, id := range []string{fakeBotID, fakeRequesterID} {
		if err := s.State.MemberAdd(&discordgo.Member{GuildID: fakeGuildID, User: &discordgo.User{ID: id}}); err != nil {
			t.Fatalf("cache member %s: %v", id, err)
		}
	}
}

func TestThreadHistoryGuardLive_ignores_cached_overwrites_that_would_grant_the_requester(t *testing.T) {
	// Given: Discord now denies the requester Read Message History on the
	// parent, while the cache still holds the parent with no overwrites.
	discord := newPrivateThreadDiscord(t)
	discord.parentOverride = []*discordgo.PermissionOverwrite{
		{ID: fakeRequesterID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionReadMessageHistory},
	}
	s := discord.session()
	cacheThread(t, s, discord.everyonePerms, nil)
	if cached, _ := s.State.UserChannelPermissions(fakeRequesterID, fakeParentID); cached&threadHistoryReadPermissions != threadHistoryReadPermissions {
		t.Fatalf("expected the stale cache to grant read access, got %#x", cached)
	}
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertNoHistoryRead(t, discord, fetcher, messages, err)
	if !strings.Contains(err.Error(), "lacks View Channel or Read Message History") {
		t.Fatalf("expected the refusal to come from the requester's live permissions, got %v", err)
	}
	if !hasRequest(discord, "GET /channels/"+fakeParentID) || !hasRequest(discord, "GET /guilds/"+fakeGuildID+"/members/"+fakeRequesterID) {
		t.Fatalf("expected live reads of the parent's overwrites and the requester, got %v", discord.requests)
	}
}

func TestThreadHistoryGuardLive_ignores_cached_overwrites_that_would_deny_the_requester(t *testing.T) {
	// Given: Discord now lets the requester read, while the cache still
	// holds an old overwrite that denied them View Channel.
	discord := newPrivateThreadDiscord(t)
	s := discord.session()
	cacheThread(t, s, discord.everyonePerms, []*discordgo.PermissionOverwrite{
		{ID: fakeRequesterID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionViewChannel},
	})
	if cached, _ := s.State.UserChannelPermissions(fakeRequesterID, fakeParentID); cached&discordgo.PermissionViewChannel != 0 {
		t.Fatalf("expected the stale cache to deny View Channel, got %#x", cached)
	}
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	if err != nil || len(messages) != 1 {
		t.Fatalf("expected the live grant to be honoured, got %d messages, %v", len(messages), err)
	}
	want := append(append([]string{}, liveAccessReads...), "GET /channels/"+fakeThreadID+"/messages")
	if strings.Join(discord.requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("expected live permission reads before the history read:\n%s\ngot:\n%s", strings.Join(want, "\n"), strings.Join(discord.requests, "\n"))
	}
}

func TestThreadHistoryGuardLive_ignores_cached_bot_access(t *testing.T) {
	// Given: the cache holds the thread and lets the bot view it, but Discord
	// now denies the bot View Channel on the parent and answers 403.
	discord := newPrivateThreadDiscord(t)
	discord.parentOverride = []*discordgo.PermissionOverwrite{
		{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionViewChannel},
	}
	s := discord.session()
	cacheThread(t, s, discord.everyonePerms, nil)
	if cached, _ := s.State.UserChannelPermissions(fakeBotID, fakeParentID); cached&discordgo.PermissionViewChannel == 0 {
		t.Fatalf("expected the stale cache to let the bot view the parent, got %#x", cached)
	}
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertNoHistoryRead(t, discord, fetcher, messages, err)
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) || restErr.Response.StatusCode != http.StatusForbidden ||
		restErr.Message == nil || restErr.Message.Code != discordgo.ErrCodeMissingAccess {
		t.Fatalf("expected Discord's live 403 Missing Access for the bot, got %v", err)
	}
}

func TestThreadHistoryGuardLive_refuses_a_fresh_check_after_access_is_lost(t *testing.T) {
	cases := map[string]struct {
		revoke    func(d *privateThreadDiscord)
		botRefuse bool // Discord refuses the bot itself (403), not the guard's permission check.
	}{
		"requester denied Read Message History on the parent": {revoke: func(d *privateThreadDiscord) {
			d.parentOverride = append(d.parentOverride,
				&discordgo.PermissionOverwrite{ID: fakeRequesterID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionReadMessageHistory})
		}},
		"requester denied View Channel on the parent": {revoke: func(d *privateThreadDiscord) {
			d.parentOverride = append(d.parentOverride,
				&discordgo.PermissionOverwrite{ID: fakeRequesterID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionViewChannel})
		}},
		"requester loses the role that gave Read Message History": {revoke: func(d *privateThreadDiscord) {
			d.members[fakeRequesterID] = nil
		}},
		"requester removed from the private thread": {revoke: func(d *privateThreadDiscord) {
			delete(d.threadMembers, fakeRequesterID)
		}},
		"bot denied View Channel on the parent": {botRefuse: true, revoke: func(d *privateThreadDiscord) {
			d.parentOverride = append(d.parentOverride,
				&discordgo.PermissionOverwrite{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionViewChannel})
		}},
		"bot removed from the private thread": {botRefuse: true, revoke: func(d *privateThreadDiscord) {
			delete(d.threadMembers, fakeBotID)
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Given: the requester reads through a role, and the bot through
			// its own overwrite, so each can lose access on its own.
			discord := newPrivateThreadDiscord(t)
			discord.everyonePerms = discordgo.PermissionViewChannel | discordgo.PermissionSendMessages
			discord.roles = []*discordgo.Role{{ID: regressionRoleID, Name: "reader", Permissions: discordgo.PermissionReadMessageHistory}}
			discord.members[fakeRequesterID] = []string{regressionRoleID}
			discord.parentOverride = []*discordgo.PermissionOverwrite{
				{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Allow: discordgo.PermissionReadMessageHistory},
			}
			s := discord.session()
			fetcher := &countingFetcher{session: s}

			first, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)
			if err != nil || len(first) != 1 {
				t.Fatalf("expected the first check to allow the read, got %d messages, %v", len(first), err)
			}
			want := append(append([]string{}, liveAccessReads...), "GET /channels/"+fakeThreadID+"/messages")
			if strings.Join(discord.requests, "\n") != strings.Join(want, "\n") {
				t.Fatalf("expected live permission reads before the first history read:\n%s\ngot:\n%s", strings.Join(want, "\n"), strings.Join(discord.requests, "\n"))
			}

			// When: access is taken away on Discord, and the guard is asked again.
			tc.revoke(discord)
			discord.requests = nil
			fetcher.calls = 0
			second, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

			// Then: the second decision made its own reads and refused before
			// any history read.
			assertNoHistoryRead(t, discord, fetcher, second, err)
			if len(discord.requests) == 0 || discord.requests[0] != "GET /channels/"+fakeThreadID {
				t.Fatalf("expected the second check to start with a fresh read of the thread, got %v", discord.requests)
			}
			var restErr *discordgo.RESTError
			isBotRefusal := errors.As(err, &restErr) && restErr.Response.StatusCode == http.StatusForbidden
			if isBotRefusal != tc.botRefuse {
				t.Fatalf("Discord refused the bot = %t, want %t: %v", isBotRefusal, tc.botRefuse, err)
			}
			if !tc.botRefuse && !hasRequest(discord, "GET /guilds/"+fakeGuildID+"/members/"+fakeRequesterID) {
				t.Fatalf("expected a fresh read of the requester's member record, got %v", discord.requests)
			}
		})
	}
}
