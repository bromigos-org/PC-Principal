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
// against privateThreadDiscord, the REST stand-in in thread_history_guard_test.go.
// These tests add no fake behaviour of their own. The live Discord API was not
// called. What they rely on is Discord's published documentation, API v10, read
// on 2026-12-28 from https://github.com/discord/discord-api-docs at commit
// 391bea74b9b5850901ccc1c61443f7adf31ce5d1 (developers/...):
//
//   - GET /channels/{channel.id} (resources/channel.mdx:391, "Get Channel")
//     returns the channel object, with the parent's permission_overwrites as
//     they are now. 403 means the token "did not have permission to the
//     resource" (topics/opcodes-and-status-codes.mdx:125), with JSON code
//     50001 Missing access (:263); 10003 Unknown channel (:144);
//   - a private thread can be viewed only by those invited to it or holding
//     MANAGE_THREADS (topics/threads.mdx:79). That is why the stand-in answers
//     403 Missing Access once the bot is removed from the thread;
//   - GET /channels/{id}/thread-members/{user.id} (resources/channel.mdx:766-769)
//     "returns a 404 response" for a user who is not a member: 10007 Unknown
//     member (topics/opcodes-and-status-codes.mdx:148);
//   - GET /channels/{id}/messages (resources/message.mdx:935-941) requires
//     VIEW_CHANNEL for the current user, and without READ_MESSAGE_HISTORY
//     "no messages will be returned";
//   - GET /users/@me (resources/user.mdx, "Get Current User") returns the
//     bot's own user, whose id the guard then reads as a guild member
//     (GET /guilds/{id}/members/{user.id}, resources/guild.mdx, "Get Guild
//     Member") to compute the bot's permissions from its live roles;
//   - overwrites apply in the order @everyone deny/allow, role deny/allow,
//     member deny/allow (topics/permissions.mdx:119-131 and the pseudocode at
//     :150-180). The stand-in's botPermissions applies them to the bot's
//     roles too, so a bot can lose View Channel by losing a role;
//   - the client: in discordgo v0.29.1-0.20260214123928-f43dd94faaac (go.mod),
//     Session.Channel, Guild, GuildMember, ThreadMember and User are REST
//     requests that never read State (restapi.go:1665, :591, :850, :2849, :333).
//
// TestThreadHistoryGuardLive_fake_discord_refuses_each_revoked_state shows that
// the stand-in itself refuses each revoked state these tests use, as cited.

// liveAccessReads are the permission reads the guard makes, in order, for the
// invited requester of a private thread, before the history read: the bot's
// own identity and member record come before the requester's.
var liveAccessReads = []string{
	"GET /channels/" + fakeThreadID,
	"GET /channels/" + fakeParentID,
	"GET /guilds/" + fakeGuildID,
	"GET /users/@me",
	"GET /guilds/" + fakeGuildID + "/members/" + fakeBotID,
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

// cachedPermissions reads what the session's cache says a user may do in a
// channel. A failed lookup returns 0, which would pass for a deny, so it fails
// the test instead of standing in for the cache's answer.
func cachedPermissions(t *testing.T, s *discordgo.Session, userID, channelID string) int64 {
	t.Helper()
	permissions, err := s.State.UserChannelPermissions(userID, channelID)
	if err != nil {
		t.Fatalf("read cached permissions of %s in %s: %v", userID, channelID, err)
	}
	return permissions
}

func TestThreadHistoryGuardLive_cache_lookup_failure_is_not_a_deny(t *testing.T) {
	// Given: a session whose cache holds nothing. discordgo answers the
	// lookup with an error and 0, which reads like "no permissions".
	s := newPrivateThreadDiscord(t).session()

	// When
	permissions, err := s.State.UserChannelPermissions(fakeRequesterID, fakeParentID)

	// Then: the error must be checked, as cachedPermissions does, or a
	// missing cache would satisfy the stale-deny precondition above.
	if err == nil || permissions != 0 {
		t.Fatalf("expected an error and 0 from an empty cache, got %#x, %v", permissions, err)
	}
	// And with the thread cached the same lookup succeeds, so the three
	// preconditions read the cache's real answer.
	cacheThread(t, s, discordgo.PermissionViewChannel, nil)
	if got := cachedPermissions(t, s, fakeRequesterID, fakeParentID); got&discordgo.PermissionViewChannel == 0 {
		t.Fatalf("expected the cached @everyone View Channel, got %#x", got)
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
	if cached := cachedPermissions(t, s, fakeRequesterID, fakeParentID); cached&threadHistoryReadPermissions != threadHistoryReadPermissions {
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
	if cached := cachedPermissions(t, s, fakeRequesterID, fakeParentID); cached&discordgo.PermissionViewChannel != 0 {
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
	if cached := cachedPermissions(t, s, fakeBotID, fakeParentID); cached&discordgo.PermissionViewChannel == 0 {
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
		botDenied bool // The guard refuses on the bot's live permissions, with no 403.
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
		"bot loses the overwrite that gave Read Message History": {botDenied: true, revoke: func(d *privateThreadDiscord) {
			d.parentOverride = nil
		}},
		"bot denied Read Message History on the parent": {botDenied: true, revoke: func(d *privateThreadDiscord) {
			d.parentOverride = []*discordgo.PermissionOverwrite{
				{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionReadMessageHistory},
			}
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
			if tc.botDenied {
				if !strings.Contains(err.Error(), "bot "+fakeBotID+" lacks View Channel or Read Message History") ||
					!hasRequest(discord, "GET /guilds/"+fakeGuildID+"/members/"+fakeBotID) {
					t.Fatalf("expected a refusal on a fresh read of the bot's permissions, got %v after %v", err, discord.requests)
				}
			} else if !tc.botRefuse && !hasRequest(discord, "GET /guilds/"+fakeGuildID+"/members/"+fakeRequesterID) {
				t.Fatalf("expected a fresh read of the requester's member record, got %v", discord.requests)
			}
		})
	}
}

func TestThreadHistoryGuardLive_fake_discord_refuses_each_revoked_state(t *testing.T) {
	// Each state the tests above revoke, and the refusal Discord documents
	// for it (citations at the top of this file). The stand-in must refuse it
	// on its own, so the guard's refusal is never the only thing closing it.
	type refusal struct {
		route  string
		status int
		code   int
	}
	missingAccess := func(route string) refusal {
		return refusal{route, http.StatusForbidden, discordgo.ErrCodeMissingAccess}
	}
	cases := map[string]struct {
		revoke  func(d *privateThreadDiscord)
		refuses []refusal
	}{
		"bot denied View Channel on the parent": {
			revoke: func(d *privateThreadDiscord) {
				d.parentOverride = append(d.parentOverride,
					&discordgo.PermissionOverwrite{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionViewChannel})
			},
			refuses: []refusal{
				missingAccess("thread"), missingAccess("parent"), missingAccess("messages"), missingAccess("thread-member"),
			},
		},
		"bot removed from the private thread": {
			revoke: func(d *privateThreadDiscord) { delete(d.threadMembers, fakeBotID) },
			refuses: []refusal{
				missingAccess("thread"), missingAccess("messages"), missingAccess("thread-member"),
			},
		},
		"requester removed from the private thread": {
			revoke: func(d *privateThreadDiscord) { delete(d.threadMembers, fakeRequesterID) },
			refuses: []refusal{
				{"thread-member", http.StatusNotFound, discordgo.ErrCodeUnknownMember},
			},
		},
		"requester no longer in the guild": {
			revoke: func(d *privateThreadDiscord) { delete(d.members, fakeRequesterID) },
			refuses: []refusal{
				{"member", http.StatusNotFound, discordgo.ErrCodeUnknownMember},
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			d := newPrivateThreadDiscord(t)
			tc.revoke(d)
			s := d.session()
			for _, want := range tc.refuses {
				var err error
				switch want.route {
				case "thread":
					_, err = s.Channel(fakeThreadID)
				case "parent":
					_, err = s.Channel(fakeParentID)
				case "messages":
					_, err = s.ChannelMessages(fakeThreadID, recentMessageLimit, "", "", "")
				case "thread-member":
					_, err = s.ThreadMember(fakeThreadID, fakeRequesterID, false)
				case "member":
					_, err = s.GuildMember(fakeGuildID, fakeRequesterID)
				}
				var restErr *discordgo.RESTError
				if !errors.As(err, &restErr) || restErr.Response.StatusCode != want.status ||
					restErr.Message == nil || restErr.Message.Code != want.code {
					t.Fatalf("%s: expected HTTP %d with code %d, got %v", want.route, want.status, want.code, err)
				}
			}
		})
	}

	t.Run("bot without Read Message History is served no messages", func(t *testing.T) {
		d := newPrivateThreadDiscord(t)
		d.parentOverride = []*discordgo.PermissionOverwrite{
			{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionReadMessageHistory},
		}
		messages, err := d.session().ChannelMessages(fakeThreadID, recentMessageLimit, "", "", "")
		if err != nil || messages == nil || len(messages) != 0 {
			t.Fatalf("expected an empty array, as resources/message.mdx:941 documents, got %d messages, %v", len(messages), err)
		}
	})
}

func TestThreadHistoryGuardLive_bot_losing_only_read_message_history_is_refused_before_fetching(t *testing.T) {
	// The bot keeps View Channel and loses only Read Message History. Discord
	// answers no read with 403 then: it serves an empty history
	// (resources/message.mdx:941). The guard must refuse on the bot's live
	// permissions before it asks for the history at all.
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

	// When: the bot's own overwrite stops granting Read Message History.
	discord.parentOverride = nil
	discord.requests = nil
	fetcher.calls = 0
	second, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertNoHistoryRead(t, discord, fetcher, second, err)
	want := liveAccessReads[:5]
	if strings.Join(discord.requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("expected fresh reads up to the bot's member record, then a refusal:\n%s\ngot:\n%s", strings.Join(want, "\n"), strings.Join(discord.requests, "\n"))
	}
}

// cacheBotOverwrite caches the thread with the given member overwrite for
// the bot on the parent, and checks what the cache now says the bot may do.
func cacheBotOverwrite(t *testing.T, s *discordgo.Session, everyone int64, overwrite *discordgo.PermissionOverwrite) int64 {
	t.Helper()
	var overwrites []*discordgo.PermissionOverwrite
	if overwrite != nil {
		overwrites = append(overwrites, overwrite)
	}
	cacheThread(t, s, everyone, overwrites)
	return cachedPermissions(t, s, fakeBotID, fakeParentID)
}

func TestThreadHistoryGuardLive_ignores_cached_bot_read_message_history_that_would_grant(t *testing.T) {
	// Given: Discord now denies the bot Read Message History on the parent
	// (no 403 anywhere), while the cache still grants it.
	discord := newPrivateThreadDiscord(t)
	discord.parentOverride = []*discordgo.PermissionOverwrite{
		{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionReadMessageHistory},
	}
	s := discord.session()
	if cached := cacheBotOverwrite(t, s, discord.everyonePerms, nil); cached&threadHistoryReadPermissions != threadHistoryReadPermissions {
		t.Fatalf("expected the stale cache to let the bot read history, got %#x", cached)
	}
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertNoHistoryRead(t, discord, fetcher, messages, err)
	if !strings.Contains(err.Error(), "bot "+fakeBotID+" lacks View Channel or Read Message History") {
		t.Fatalf("expected the refusal to come from the bot's live permissions, got %v", err)
	}
}

func TestThreadHistoryGuardLive_ignores_cached_bot_read_message_history_that_would_deny(t *testing.T) {
	// Given: Discord now lets the bot read history, while the cache still
	// holds an old overwrite that denied it Read Message History.
	discord := newPrivateThreadDiscord(t)
	s := discord.session()
	stale := &discordgo.PermissionOverwrite{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionReadMessageHistory}
	if cached := cacheBotOverwrite(t, s, discord.everyonePerms, stale); cached&discordgo.PermissionReadMessageHistory != 0 {
		t.Fatalf("expected the stale cache to deny the bot Read Message History, got %#x", cached)
	}
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	if err != nil || len(messages) != 1 {
		t.Fatalf("expected the live grant to be honoured, got %d messages, %v", len(messages), err)
	}
}

// revokeAfter serves the stand-in's answers, and changes Discord's state
// once the request named by after has been answered, as a moderator acting
// between two of the guard's reads would. Each later answer reflects the new
// state, as Discord's would.
func revokeAfter(d *privateThreadDiscord, s *discordgo.Session, after string, revoke func()) {
	done := false
	s.Client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		resp, err := d.serve(req)
		if !done && d.requests[len(d.requests)-1] == after {
			done = true
			revoke()
		}
		return resp, err
	})}
}

const botRoleID = "1300000000000000019"

func TestThreadHistoryGuardLive_refuses_a_bot_that_loses_a_read_permission_after_the_channel_reads(t *testing.T) {
	// The thread and parent reads answer 200, so no 403 refuses the bot.
	// Its View Channel then goes, before the guard reads its member record
	// or the guild: the guard's own check of the bot's live permissions is
	// all that stops the history read.
	cases := map[string]struct {
		after  string
		revoke func(d *privateThreadDiscord)
		lacks  int64
	}{
		"bot's role that gave View Channel is removed": {
			after:  "GET /channels/" + fakeParentID,
			revoke: func(d *privateThreadDiscord) { d.members[fakeBotID] = nil },
			lacks:  discordgo.PermissionViewChannel,
		},
		"bot's role loses View Channel in the server settings": {
			after:  "GET /channels/" + fakeParentID,
			revoke: func(d *privateThreadDiscord) { d.roles[0].Permissions = discordgo.PermissionReadMessageHistory },
			lacks:  discordgo.PermissionViewChannel,
		},
		"bot's role loses Read Message History in the server settings": {
			after:  "GET /channels/" + fakeParentID,
			revoke: func(d *privateThreadDiscord) {
				d.roles[0].Permissions = discordgo.PermissionViewChannel
				d.everyonePerms = discordgo.PermissionSendMessages
			},
			lacks:  discordgo.PermissionReadMessageHistory,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Given: @everyone may read history but not view the parent; the
			// bot views it through its role, and the requester through a role
			// of its own. So each revocation takes exactly one of the two
			// permissions from the bot.
			discord := newPrivateThreadDiscord(t)
			discord.everyonePerms = discordgo.PermissionSendMessages | discordgo.PermissionReadMessageHistory
			discord.roles = []*discordgo.Role{
				{ID: botRoleID, Name: "bot", Permissions: threadHistoryReadPermissions},
				{ID: regressionRoleID, Name: "reader", Permissions: threadHistoryReadPermissions},
			}
			discord.members[fakeBotID] = []string{botRoleID}
			discord.members[fakeRequesterID] = []string{regressionRoleID}
			s := discord.session()
			revokeAfter(discord, s, tc.after, func() { tc.revoke(discord) })
			fetcher := &countingFetcher{session: s}

			// When
			messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

			// Then
			assertNoHistoryRead(t, discord, fetcher, messages, err)
			var restErr *discordgo.RESTError
			if errors.As(err, &restErr) {
				t.Fatalf("expected a refusal with no Discord error behind it, got %v", err)
			}
			if !strings.Contains(err.Error(), "bot "+fakeBotID+" lacks View Channel or Read Message History") {
				t.Fatalf("expected the refusal to come from the bot's live permissions, got %v", err)
			}
			if got := discord.botPermissions() & threadHistoryReadPermissions; got != threadHistoryReadPermissions&^tc.lacks {
				t.Fatalf("expected the revocation to take only %#x from the bot, left %#x", tc.lacks, got)
			}
			want := liveAccessReads[:5]
			if strings.Join(discord.requests, "\n") != strings.Join(want, "\n") {
				t.Fatalf("expected the channel reads to succeed and the guard to stop at the bot's member record:\n%s\ngot:\n%s", strings.Join(want, "\n"), strings.Join(discord.requests, "\n"))
			}
		})
	}
}

func TestThreadHistoryGuardLive_fake_discord_counts_the_bots_roles(t *testing.T) {
	// The bot views the parent only through its role, as Discord counts
	// roles; without the role, Discord answers 403 Missing Access.
	d := newPrivateThreadDiscord(t)
	d.everyonePerms = discordgo.PermissionSendMessages
	d.roles = []*discordgo.Role{{ID: botRoleID, Name: "bot", Permissions: threadHistoryReadPermissions}}
	d.members[fakeBotID] = []string{botRoleID}
	s := d.session()
	if _, err := s.Channel(fakeParentID); err != nil {
		t.Fatalf("expected the role to let the bot view the parent, got %v", err)
	}
	d.members[fakeBotID] = nil
	_, err := s.Channel(fakeParentID)
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) || restErr.Response.StatusCode != http.StatusForbidden ||
		restErr.Message == nil || restErr.Message.Code != discordgo.ErrCodeMissingAccess {
		t.Fatalf("expected 403 Missing Access once the role is gone, got %v", err)
	}
	// A role overwrite on the parent that denies the bot's role takes it away too.
	d.members[fakeBotID] = []string{botRoleID}
	d.parentOverride = []*discordgo.PermissionOverwrite{{ID: botRoleID, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionViewChannel}}
	if _, err := s.Channel(fakeParentID); !errors.As(err, &restErr) || restErr.Response.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 once a role overwrite denies View Channel, got %v", err)
	}
}
