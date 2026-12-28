package commands

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

// privateThreadDiscord stands in for Discord's REST API (v10) for one guild
// that has a text channel and a private thread under it. It serves only the
// GET routes the guard and the history fetch use, and refuses the rest the
// way Discord does. Its answers follow Discord's documentation as cited for
// the 2026-12-14 review of PC-Principal#65:
//
//   - GET /channels/{id} (https://discord.com/developers/docs/resources/channel#get-channel):
//     channel IDs are uint64 snowflakes (https://discord.com/developers/docs/reference#snowflakes).
//     The fixture uses 400 Invalid Form Body for malformed route IDs and
//     404 Unknown Channel (10003) for an id it does not know, 403 Missing Access
//     (50001) for a channel the bot cannot view (a private thread it was not
//     invited to and cannot manage);
//   - GET /channels/{id}/messages (https://discord.com/developers/docs/resources/channel#get-channel-messages):
//     returns an array of message objects and requires View Channel. The
//     endpoint separately says that without Read Message History "no messages
//     will be returned". The fixture uses 403 Missing Access for a channel
//     the bot cannot view, and an empty array for a visible channel without
//     history permission. Limit must be 1 to 100 (400 Invalid Form Body,
//     50035, otherwise). The before, after, and around cursors are
//     snowflakes and mutually exclusive. Discord's Snowflakes reference
//     (https://discord.com/developers/docs/reference#snowflakes) defines
//     their unsigned 64-bit representation;
//   - GET /channels/{id}/thread-members/{user} (#get-thread-member): "returns a
//     404 response" when the user is not a member (Unknown Member, 10007);
//   - GET /guilds/{id} (https://discord.com/developers/docs/resources/guild#get-guild),
//     404 Unknown Guild (10004); GET /guilds/{id}/members/{user}
//     (#get-guild-member), 404 Unknown Member (10007);
//   - GET /users/@me (https://discord.com/developers/docs/resources/user#get-current-user)
//     returns the user the token belongs to; GET /users/{id}
//     (#get-user) returns that user, and 404 Unknown User (10013) for an
//     id Discord does not know (topics/opcodes-and-status-codes, JSON error
//     codes). Read 2026-12-28 for PC-Principal#98;
//   - Authentication (https://discord.com/developers/docs/reference#authentication):
//     bot requests use the Bot scheme with the configured bot credential.
//     The fixture accepts only its test-local authorization value and
//     returns 401 otherwise. It returns 404 with code 0 for an unserved
//     route and 405 for a verb a route does not serve.
//
// The live API was not called from this run; the shapes are the documented ones.
type privateThreadDiscord struct {
	t *testing.T

	everyonePerms  int64
	roles          []*discordgo.Role
	parentOverride []*discordgo.PermissionOverwrite
	members        map[string][]string // user id -> role ids
	threadMembers  map[string]bool

	timeoutUntil *time.Time
	requests     []string
}

const (
	fakeGuildID     = "1300000000000000010"
	fakeParentID    = "1300000000000000011"
	fakeThreadID    = "1300000000000000012"
	fakeBotID       = "1300000000000000013"
	fakeRequesterID = "1300000000000000014"
	historyBeforeID = "1300000000000000009"
)

func newPrivateThreadDiscord(t *testing.T) *privateThreadDiscord {
	return &privateThreadDiscord{
		t:             t,
		everyonePerms: discordgo.PermissionViewChannel | discordgo.PermissionReadMessageHistory | discordgo.PermissionSendMessages,
		members: map[string][]string{
			fakeBotID:       nil,
			fakeRequesterID: nil,
		},
		threadMembers: map[string]bool{fakeBotID: true, fakeRequesterID: true},
	}
}

func (d *privateThreadDiscord) botAuthorization() string {
	// Use a test name as the opaque fixture value, with no Discord credential.
	return "Bot " + d.t.Name()
}

func (d *privateThreadDiscord) session() *discordgo.Session {
	d.t.Helper()
	s, err := discordgo.New(d.botAuthorization())
	if err != nil {
		d.t.Fatalf("new discord session: %v", err)
	}
	s.State.User = &discordgo.User{ID: fakeBotID, Bot: true}
	s.MaxRestRetries = 0
	s.Client = &http.Client{Transport: roundTripFunc(d.serve)}
	return s
}

func (d *privateThreadDiscord) historyRequests() int {
	count := 0
	for _, request := range d.requests {
		if strings.HasPrefix(request, "GET /channels/"+fakeThreadID+"/messages") {
			count++
		}
	}
	return count
}

func (d *privateThreadDiscord) serve(req *http.Request) (*http.Response, error) {
	path := strings.TrimPrefix(req.URL.Path, "/api/v"+discordgo.APIVersion)
	d.requests = append(d.requests, req.Method+" "+path)
	if req.Header.Get("Authorization") != d.botAuthorization() {
		return discordError(http.StatusUnauthorized, 0, "401: Unauthorized"), nil
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	known := len(parts) >= 2 && (parts[0] == "channels" || parts[0] == "guilds" || parts[0] == "users")
	if !known {
		return discordError(http.StatusNotFound, 0, "404: Not Found"), nil
	}
	if req.Method != http.MethodGet {
		return discordError(http.StatusMethodNotAllowed, 0, "405: Method Not Allowed"), nil
	}
	if parts[0] == "users" && len(parts) == 2 {
		return d.user(parts[1])
	}
	if _, err := strconv.ParseUint(parts[1], 10, 64); err != nil {
		return discordError(http.StatusBadRequest, discordgo.ErrCodeInvalidFormBody, "Invalid Form Body"), nil
	}
	if len(parts) == 4 && (parts[0] == "channels" && parts[2] == "thread-members" ||
		parts[0] == "guilds" && parts[2] == "members") {
		if _, err := strconv.ParseUint(parts[3], 10, 64); err != nil {
			return discordError(http.StatusBadRequest, discordgo.ErrCodeInvalidFormBody, "Invalid Form Body"), nil
		}
	}
	switch {
	case parts[0] == "channels" && len(parts) == 2:
		return d.channel(parts[1])
	case parts[0] == "channels" && len(parts) == 3 && parts[2] == "messages":
		return d.messages(parts[1], req)
	case parts[0] == "channels" && len(parts) == 4 && parts[2] == "thread-members":
		return d.threadMember(parts[1], parts[3])
	case parts[0] == "guilds" && len(parts) == 2:
		return d.guild(parts[1])
	case parts[0] == "guilds" && len(parts) == 4 && parts[2] == "members":
		return d.guildMember(parts[1], parts[3])
	}
	return discordError(http.StatusNotFound, 0, "404: Not Found"), nil
}

// botPermissions applies Discord's order (topics/permissions, "Permission
// Overwrites") to the fixture bot without using the calculation under test:
// @everyone and the bot's roles from the guild, then the parent's @everyone
// overwrite, its role overwrites together, then its member overwrite. The
// fixture never makes the bot owner or Administrator.
func (d *privateThreadDiscord) botPermissions() int64 {
	held := map[string]bool{}
	for _, id := range d.members[fakeBotID] {
		held[id] = true
	}
	permissions := d.everyonePerms
	for _, role := range d.roles {
		if held[role.ID] {
			permissions |= role.Permissions
		}
	}
	for _, overwrite := range d.parentOverride {
		if overwrite.Type == discordgo.PermissionOverwriteTypeRole && overwrite.ID == fakeGuildID {
			permissions = permissions&^overwrite.Deny | overwrite.Allow
		}
	}
	var deny, allow int64
	for _, overwrite := range d.parentOverride {
		if overwrite.Type == discordgo.PermissionOverwriteTypeRole && held[overwrite.ID] {
			deny |= overwrite.Deny
			allow |= overwrite.Allow
		}
	}
	permissions = permissions&^deny | allow
	for _, overwrite := range d.parentOverride {
		if overwrite.Type == discordgo.PermissionOverwriteTypeMember && overwrite.ID == fakeBotID {
			permissions = permissions&^overwrite.Deny | overwrite.Allow
		}
	}
	return permissions
}

func (d *privateThreadDiscord) visible(channelID string) (bool, bool) {
	permissions := d.botPermissions()
	canView := permissions&discordgo.PermissionViewChannel != 0
	switch channelID {
	case fakeParentID:
		return true, canView
	case fakeThreadID:
		return true, canView && (d.threadMembers[fakeBotID] || permissions&discordgo.PermissionManageThreads != 0)
	}
	return false, false
}

func (d *privateThreadDiscord) channel(channelID string) (*http.Response, error) {
	exists, sees := d.visible(channelID)
	if !exists {
		return discordError(http.StatusNotFound, discordgo.ErrCodeUnknownChannel, "Unknown Channel"), nil
	}
	if !sees {
		return discordError(http.StatusForbidden, discordgo.ErrCodeMissingAccess, "Missing Access"), nil
	}
	if channelID == fakeParentID {
		return discordJSON(d.t, &discordgo.Channel{ID: fakeParentID, GuildID: fakeGuildID, Type: discordgo.ChannelTypeGuildText, Name: "general", PermissionOverwrites: d.parentOverride}), nil
	}
	return discordJSON(d.t, &discordgo.Channel{ID: fakeThreadID, GuildID: fakeGuildID, ParentID: fakeParentID, Type: discordgo.ChannelTypeGuildPrivateThread, Name: "secret"}), nil
}

func (d *privateThreadDiscord) messages(channelID string, req *http.Request) (*http.Response, error) {
	exists, sees := d.visible(channelID)
	if !exists {
		return discordError(http.StatusNotFound, discordgo.ErrCodeUnknownChannel, "Unknown Channel"), nil
	}
	if !sees {
		return discordError(http.StatusForbidden, discordgo.ErrCodeMissingAccess, "Missing Access"), nil
	}
	query := req.URL.Query()
	if query.Has("limit") {
		if limit, err := strconv.Atoi(query.Get("limit")); err != nil || limit < 1 || limit > 100 {
			return discordError(http.StatusBadRequest, discordgo.ErrCodeInvalidFormBody, "Invalid Form Body"), nil
		}
	}
	var hasCursor bool
	for _, name := range []string{"before", "after", "around"} {
		values, present := query[name]
		if !present {
			continue
		}
		if hasCursor || len(values) != 1 {
			return discordError(http.StatusBadRequest, discordgo.ErrCodeInvalidFormBody, "Invalid Form Body"), nil
		}
		if _, err := strconv.ParseUint(values[0], 10, 64); err != nil {
			return discordError(http.StatusBadRequest, discordgo.ErrCodeInvalidFormBody, "Invalid Form Body"), nil
		}
		hasCursor = true
	}
	if d.botPermissions()&discordgo.PermissionReadMessageHistory == 0 {
		return discordJSON(d.t, []*discordgo.Message{}), nil
	}
	return discordJSON(d.t, []*discordgo.Message{
		{ID: "1300000000000000002", ChannelID: channelID, Content: "only for the invited", Author: &discordgo.User{ID: "1300000000000000015"}},
	}), nil
}

func (d *privateThreadDiscord) threadMember(channelID, userID string) (*http.Response, error) {
	exists, sees := d.visible(channelID)
	if !exists {
		return discordError(http.StatusNotFound, discordgo.ErrCodeUnknownChannel, "Unknown Channel"), nil
	}
	if !sees {
		return discordError(http.StatusForbidden, discordgo.ErrCodeMissingAccess, "Missing Access"), nil
	}
	if channelID != fakeThreadID || !d.threadMembers[userID] {
		return discordError(http.StatusNotFound, discordgo.ErrCodeUnknownMember, "Unknown Member"), nil
	}
	return discordJSON(d.t, &discordgo.ThreadMember{ID: channelID, UserID: userID}), nil
}

func (d *privateThreadDiscord) guild(guildID string) (*http.Response, error) {
	if guildID != fakeGuildID {
		return discordError(http.StatusNotFound, discordgo.ErrCodeUnknownGuild, "Unknown Guild"), nil
	}
	roles := append([]*discordgo.Role{{ID: fakeGuildID, Name: "@everyone", Permissions: d.everyonePerms}}, d.roles...)
	return discordJSON(d.t, &discordgo.Guild{ID: fakeGuildID, Name: "Bromigos", OwnerID: "1300000000000000016", Roles: roles}), nil
}

func (d *privateThreadDiscord) guildMember(guildID, userID string) (*http.Response, error) {
	roles, ok := d.members[userID]
	if guildID != fakeGuildID || !ok {
		return discordError(http.StatusNotFound, discordgo.ErrCodeUnknownMember, "Unknown Member"), nil
	}
	member := &discordgo.Member{GuildID: guildID, User: &discordgo.User{ID: userID}, Roles: roles}
	if userID == fakeRequesterID {
		member.CommunicationDisabledUntil = d.timeoutUntil
	}
	return discordJSON(d.t, member), nil
}

// user serves GET /users/{id}: @me is the bot, and any id the guild knows
// as a member (or its owner) is a user Discord knows.
func (d *privateThreadDiscord) user(userID string) (*http.Response, error) {
	if userID == "@me" {
		return discordJSON(d.t, &discordgo.User{ID: fakeBotID, Username: "pc-principal", Bot: true}), nil
	}
	if _, err := strconv.ParseUint(userID, 10, 64); err != nil {
		return discordError(http.StatusBadRequest, discordgo.ErrCodeInvalidFormBody, "Invalid Form Body"), nil
	}
	if _, ok := d.members[userID]; !ok && userID != fakeOwnerID {
		return discordError(http.StatusNotFound, discordgo.ErrCodeUnknownUser, "Unknown User"), nil
	}
	return discordJSON(d.t, &discordgo.User{ID: userID}), nil
}

func discordError(status, code int, message string) *http.Response {
	body, _ := json.Marshal(map[string]any{"message": message, "code": code})
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body)))}
}

func discordJSON(t *testing.T, value any) *http.Response {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode fake Discord answer: %v", err)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body)))}
}

// countingFetcher wraps the real ChannelMessages so a test sees every call
// the guard makes to the history fetcher.
type countingFetcher struct {
	session *discordgo.Session
	calls   int
}

func (f *countingFetcher) fetch(channelID string, limit int, beforeID, afterID, aroundID string, options ...discordgo.RequestOption) ([]*discordgo.Message, error) {
	f.calls++
	return f.session.ChannelMessages(channelID, limit, beforeID, afterID, aroundID, options...)
}

func assertNoHistoryRead(t *testing.T, discord *privateThreadDiscord, fetcher *countingFetcher, messages []*discordgo.Message, err error) {
	t.Helper()
	if !errors.Is(err, errThreadHistoryDenied) {
		t.Fatalf("expected the guard to refuse, got %v", err)
	}
	if messages != nil {
		t.Fatalf("expected no messages, got %d", len(messages))
	}
	if fetcher.calls != 0 {
		t.Fatalf("expected the history fetcher never to be called, got %d calls", fetcher.calls)
	}
	if n := discord.historyRequests(); n != 0 {
		t.Fatalf("expected zero history requests to Discord, got %d in %v", n, discord.requests)
	}
}

func TestThreadHistoryGuard_reads_history_for_a_requester_with_read_access(t *testing.T) {
	// Given
	discord := newPrivateThreadDiscord(t)
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	if err != nil {
		t.Fatalf("expected history for an invited member with read access, got %v", err)
	}
	if len(messages) != 1 || messages[0].Content != "only for the invited" {
		t.Fatalf("expected the thread's message, got %#v", messages)
	}
	if fetcher.calls != 1 {
		t.Fatalf("expected one history fetch, got %d", fetcher.calls)
	}
	want := []string{
		"GET /channels/" + fakeThreadID,
		"GET /channels/" + fakeParentID,
		"GET /guilds/" + fakeGuildID,
		"GET /users/@me",
		"GET /guilds/" + fakeGuildID + "/members/" + fakeBotID,
		"GET /guilds/" + fakeGuildID + "/members/" + fakeRequesterID,
		"GET /channels/" + fakeThreadID + "/thread-members/" + fakeRequesterID,
		"GET /channels/" + fakeThreadID + "/messages",
	}
	if strings.Join(discord.requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("expected fresh permission reads before the history read:\n%s\ngot:\n%s", strings.Join(want, "\n"), strings.Join(discord.requests, "\n"))
	}
}

func TestThreadHistoryGuard_refuses_a_requester_without_read_access(t *testing.T) {
	cases := map[string]func(d *privateThreadDiscord){
		"no Read Message History on the parent": func(d *privateThreadDiscord) {
			d.parentOverride = []*discordgo.PermissionOverwrite{
				{ID: fakeGuildID, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionReadMessageHistory},
				{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Allow: discordgo.PermissionReadMessageHistory},
			}
		},
		"no View Channel for the requester's own overwrite": func(d *privateThreadDiscord) {
			d.parentOverride = []*discordgo.PermissionOverwrite{{ID: fakeRequesterID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionViewChannel}}
		},
		"not invited to the private thread": func(d *privateThreadDiscord) {
			delete(d.threadMembers, fakeRequesterID)
		},
		"not in the guild any more": func(d *privateThreadDiscord) {
			delete(d.members, fakeRequesterID)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			// Given
			discord := newPrivateThreadDiscord(t)
			setup(discord)
			s := discord.session()
			fetcher := &countingFetcher{session: s}

			// When
			messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

			// Then
			assertNoHistoryRead(t, discord, fetcher, messages, err)
		})
	}
}

func TestThreadHistoryGuard_lets_a_thread_manager_read_without_being_invited(t *testing.T) {
	// Given
	discord := newPrivateThreadDiscord(t)
	discord.roles = []*discordgo.Role{{ID: "1300000000000000017", Name: "mod", Permissions: discordgo.PermissionManageThreads}}
	discord.members[fakeRequesterID] = []string{"1300000000000000017"}
	delete(discord.threadMembers, fakeRequesterID)
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	if err != nil || len(messages) != 1 {
		t.Fatalf("expected a member with Manage Threads to read the private thread, got %d messages, %v", len(messages), err)
	}
}

func TestThreadHistoryGuard_refuses_an_uninvited_moderator_during_timeout(t *testing.T) {
	d := newPrivateThreadDiscord(t)
	d.roles = []*discordgo.Role{{ID: "1300000000000000017", Permissions: discordgo.PermissionManageThreads}}
	d.members[fakeRequesterID] = []string{"1300000000000000017"}
	delete(d.threadMembers, fakeRequesterID)
	until := time.Now().Add(time.Hour)
	d.timeoutUntil = &until
	session := d.session()
	fetcher := &countingFetcher{session: session}

	messages, err := guardedThreadHistory(session, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	assertNoHistoryRead(t, d, fetcher, messages, err)
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) || restErr.Response.StatusCode != http.StatusNotFound ||
		restErr.Message == nil || restErr.Message.Code != discordgo.ErrCodeUnknownMember {
		t.Fatalf("expected the private-thread membership lookup to return 404 Unknown Member, got %v", err)
	}
}

func TestThreadHistoryGuard_fake_discord_rejects_malformed_route_ids(t *testing.T) {
	s := newPrivateThreadDiscord(t).session()
	for _, id := range []string{"thread-1", "18446744073709551616", "-1"} {
		t.Run(id, func(t *testing.T) {
			_, err := s.Channel(id)
			var restErr *discordgo.RESTError
			if !errors.As(err, &restErr) || restErr.Response.StatusCode != http.StatusBadRequest {
				t.Fatalf("expected malformed channel ID to be refused with HTTP 400, got %v", err)
			}
		})
	}
}

func TestThreadHistoryGuard_refuses_when_discord_denies_the_bot_access(t *testing.T) {
	// Given
	discord := newPrivateThreadDiscord(t)
	delete(discord.threadMembers, fakeBotID)
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertNoHistoryRead(t, discord, fetcher, messages, err)
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) || restErr.Message == nil || restErr.Message.Code != discordgo.ErrCodeMissingAccess {
		t.Fatalf("expected Discord's Missing Access to be kept in the error, got %v", err)
	}
}

func TestThreadHistoryGuard_fake_discord_refuses_the_bot_history_it_denies(t *testing.T) {
	// Given: the stand-in refuses the history read itself, as Discord does,
	// so the guard's refusal above is not the only thing keeping it closed.
	discord := newPrivateThreadDiscord(t)
	delete(discord.threadMembers, fakeBotID)
	s := discord.session()

	// When
	_, err := s.ChannelMessages(fakeThreadID, recentMessageLimit, "", "", "")

	// Then
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) || restErr.Response.StatusCode != http.StatusForbidden || restErr.Message.Code != discordgo.ErrCodeMissingAccess {
		t.Fatalf("expected 403 Missing Access, got %v", err)
	}
	if _, err := s.ChannelMessages(fakeParentID, 0, "", "", ""); err != nil {
		t.Fatalf("expected the default limit to be served, got %v", err)
	}
	if _, err := s.ChannelMessageSend(fakeParentID, "hi"); err == nil {
		t.Fatal("expected an unserved verb to be refused")
	}
}

func TestThreadHistoryGuard_fake_discord_rejects_invalid_history_queries(t *testing.T) {
	d := newPrivateThreadDiscord(t)
	s := d.session()
	for _, tc := range []struct {
		name                  string
		limit                 int
		before, after, around string
	}{
		{name: "invalid before", before: "message-9"},
		{name: "invalid after", after: "-1"},
		{name: "overflowing around", around: "18446744073709551616"},
		{name: "before and after", before: historyBeforeID, after: historyBeforeID},
		{name: "before and around", before: historyBeforeID, around: historyBeforeID},
		{name: "after and around", after: historyBeforeID, around: historyBeforeID},
		{name: "limit out of range", limit: 101},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.ChannelMessages(fakeThreadID, tc.limit, tc.before, tc.after, tc.around)
			var restErr *discordgo.RESTError
			if !errors.As(err, &restErr) || restErr.Response.StatusCode != http.StatusBadRequest ||
				restErr.Message == nil || restErr.Message.Code != discordgo.ErrCodeInvalidFormBody {
				t.Fatalf("expected 400 Invalid Form Body, got %v", err)
			}
		})
	}
}

func TestThreadHistoryGuard_fake_discord_rejects_invalid_authentication(t *testing.T) {
	d := newPrivateThreadDiscord(t)
	s := d.session()
	for name, authorization := range map[string]string{
		"missing":      "",
		"malformed":    "Bot",
		"wrong scheme": "Bearer " + strings.TrimPrefix(s.Token, "Bot "),
		"wrong bot":    "Bot " + t.Name() + "-other",
	} {
		t.Run(name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, discordgo.EndpointChannelMessages(fakeThreadID), nil)
			if err != nil {
				t.Fatal(err)
			}
			if authorization != "" {
				req.Header.Set("Authorization", authorization)
			}
			resp, err := s.Client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("expected HTTP 401, got %d", resp.StatusCode)
			}
		})
	}
}

func TestThreadHistoryGuard_fake_discord_returns_empty_history_without_bot_read_permission(t *testing.T) {
	// Discord answers a visible channel's history with an empty array, not
	// a 403, when the bot lacks Read Message History (Get Channel Messages:
	// "no messages will be returned"). The stand-in must do the same, so the
	// guard's refusal below is the only thing that tells the two apart.
	discord := newPrivateThreadDiscord(t)
	discord.parentOverride = []*discordgo.PermissionOverwrite{{
		ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionReadMessageHistory,
	}}
	messages, err := discord.session().ChannelMessages(fakeThreadID, recentMessageLimit, historyBeforeID, "", "")
	if err != nil || messages == nil || len(messages) != 0 {
		t.Fatalf("expected Discord's empty array for the bot, got %d messages, %v", len(messages), err)
	}
}

func TestThreadHistoryGuard_refuses_before_fetching_when_the_bot_lacks_read_message_history(t *testing.T) {
	// Given: the bot keeps View Channel, so Discord answers every read with
	// 200, but its own overwrite on the parent denies Read Message History.
	discord := newPrivateThreadDiscord(t)
	discord.parentOverride = []*discordgo.PermissionOverwrite{{
		ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionReadMessageHistory,
	}}
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertNoHistoryRead(t, discord, fetcher, messages, err)
	if !strings.Contains(err.Error(), "bot "+fakeBotID+" lacks View Channel or Read Message History") {
		t.Fatalf("expected the refusal to come from the bot's live permissions, got %v", err)
	}
	var restErr *discordgo.RESTError
	if errors.As(err, &restErr) {
		t.Fatalf("expected a refusal with no Discord error behind it, got %v", err)
	}
	if !hasRequest(discord, "GET /guilds/"+fakeGuildID+"/members/"+fakeBotID) {
		t.Fatalf("expected a live read of the bot's member record, got %v", discord.requests)
	}
}

func TestThreadHistoryGuard_fake_discord_serves_only_known_users(t *testing.T) {
	s := newPrivateThreadDiscord(t).session()
	me, err := s.User("@me")
	if err != nil || me.ID != fakeBotID || !me.Bot {
		t.Fatalf("expected @me to be the bot, got %#v, %v", me, err)
	}
	for id, want := range map[string]struct{ status, code int }{
		"1300000000000000099": {http.StatusNotFound, discordgo.ErrCodeUnknownUser},
		"user-1":              {http.StatusBadRequest, discordgo.ErrCodeInvalidFormBody},
	} {
		_, err := s.User(id)
		var restErr *discordgo.RESTError
		if !errors.As(err, &restErr) || restErr.Response.StatusCode != want.status ||
			restErr.Message == nil || restErr.Message.Code != want.code {
			t.Fatalf("%s: expected HTTP %d with code %d, got %v", id, want.status, want.code, err)
		}
	}
}
