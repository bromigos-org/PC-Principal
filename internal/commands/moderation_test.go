package commands

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
)

// The server in these tests: one guild with a few roles, a channel anyone
// can write in, a channel where moderators lose Manage Messages, a thread,
// and a channel in another server the bot is also in.
const (
	modGuild       = "guild-1"
	otherGuild     = "guild-2"
	everyoneRole   = "guild-1" // a guild's @everyone role has the guild's ID
	helperRole     = "role-helper"
	modsRole       = "role-mods"
	announcerRole  = "role-announcer"
	trustedRole    = "role-trusted"
	generalChannel = "1001"
	lockedChannel  = "1002"
	threadChannel  = "1003"
	elsewhere      = "2001"
)

// moderatorRolesEnv is the setting that once let a role stand in for Manage
// Messages. The bot no longer reads it; tests set it to show that it neither
// grants nor takes away the moderator commands.
const moderatorRolesEnv = "MODERATOR_ROLES"

type moderationRecorder struct {
	posts   map[string][]discordgo.MessageSend
	deletes []string
	listed  []string
}

func moderationSession(t *testing.T) (*discordgo.Session, *moderationRecorder) {
	t.Helper()
	s, err := discordgo.New("Bot test")
	if err != nil {
		t.Fatalf("new discord session: %v", err)
	}
	s.State.User = &discordgo.User{ID: "bot-1", Username: "PC Principal", Bot: true}
	guild := &discordgo.Guild{
		ID:      modGuild,
		OwnerID: "owner-1",
		Roles: []*discordgo.Role{
			{ID: everyoneRole, Permissions: discordgo.PermissionViewChannel | discordgo.PermissionSendMessages},
			{ID: helperRole, Permissions: discordgo.PermissionSendMessages},
			{ID: modsRole, Permissions: discordgo.PermissionManageMessages},
			{ID: announcerRole, Permissions: discordgo.PermissionManageMessages | discordgo.PermissionMentionEveryone},
			{ID: trustedRole, Permissions: 0},
		},
		Channels: []*discordgo.Channel{
			{ID: generalChannel, GuildID: modGuild, Name: "general", Type: discordgo.ChannelTypeGuildText},
			{ID: lockedChannel, GuildID: modGuild, Name: "locked", Type: discordgo.ChannelTypeGuildText, PermissionOverwrites: []*discordgo.PermissionOverwrite{
				{ID: modsRole, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionManageMessages},
			}},
		},
		Threads: []*discordgo.Channel{
			{ID: threadChannel, GuildID: modGuild, ParentID: lockedChannel, Name: "a thread", Type: discordgo.ChannelTypeGuildPublicThread},
		},
		Members: []*discordgo.Member{
			{GuildID: modGuild, User: &discordgo.User{ID: "member-1"}, Roles: []string{helperRole}},
			{GuildID: modGuild, User: &discordgo.User{ID: "mod-1"}, Roles: []string{modsRole}},
			{GuildID: modGuild, User: &discordgo.User{ID: "announcer-1"}, Roles: []string{announcerRole}},
			{GuildID: modGuild, User: &discordgo.User{ID: "trusted-1"}, Roles: []string{trustedRole}},
		},
	}
	if err := s.State.GuildAdd(guild); err != nil {
		t.Fatalf("add guild: %v", err)
	}
	if err := s.State.GuildAdd(&discordgo.Guild{ID: otherGuild, Channels: []*discordgo.Channel{
		{ID: elsewhere, GuildID: otherGuild, Name: "general", Type: discordgo.ChannelTypeGuildText},
	}}); err != nil {
		t.Fatalf("add other guild: %v", err)
	}
	recorder := &moderationRecorder{posts: map[string][]discordgo.MessageSend{}}
	s.Client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		path := strings.TrimPrefix(req.URL.Path, "/api/v9")
		respond := func(status int, body string) (*http.Response, error) {
			return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		parts := strings.Split(strings.Trim(path, "/"), "/")
		switch {
		case req.Method == http.MethodPost && len(parts) == 3 && parts[0] == "channels" && parts[2] == "messages":
			var sent discordgo.MessageSend
			if err := json.NewDecoder(req.Body).Decode(&sent); err != nil {
				t.Fatalf("decode message send: %v", err)
			}
			recorder.posts[parts[1]] = append(recorder.posts[parts[1]], sent)
			return respond(http.StatusOK, `{"id":"sent-1","channel_id":"`+parts[1]+`"}`)
		case req.Method == http.MethodGet && len(parts) == 3 && parts[2] == "messages":
			recorder.listed = append(recorder.listed, parts[1]+"?limit="+req.URL.Query().Get("limit"))
			return respond(http.StatusOK, `[{"id":"m-3"},{"id":"m-2"},{"id":"m-1"}]`)
		case req.Method == http.MethodDelete && len(parts) == 4 && parts[2] == "messages":
			if parts[3] == "m-2" {
				return respond(http.StatusForbidden, `{"message":"Missing Permissions"}`)
			}
			recorder.deletes = append(recorder.deletes, parts[1]+"/"+parts[3])
			return respond(http.StatusNoContent, "")
		}
		return nil, errors.New("unexpected Discord request in a test: " + req.Method + " " + path)
	})}
	return s, recorder
}

func moderatorCommand(authorID string, channelID string, guildID string, content string) *discordgo.MessageCreate {
	var roles []string
	switch authorID {
	case "member-1":
		roles = []string{helperRole}
	case "mod-1":
		roles = []string{modsRole}
	case "announcer-1":
		roles = []string{announcerRole}
	case "trusted-1":
		roles = []string{trustedRole}
	}
	m := &discordgo.MessageCreate{Message: &discordgo.Message{
		ID:        "command-1",
		ChannelID: channelID,
		GuildID:   guildID,
		Content:   "<@bot-1> " + content,
		Author:    &discordgo.User{ID: authorID, Username: authorID},
		Mentions:  []*discordgo.User{{ID: "bot-1", Username: "PC Principal", Bot: true}},
	}}
	if guildID != "" {
		m.Member = &discordgo.Member{Roles: roles}
	}
	return m
}

func lastPost(r *moderationRecorder, channelID string) *discordgo.MessageSend {
	posts := r.posts[channelID]
	if len(posts) == 0 {
		return nil
	}
	return &posts[len(posts)-1]
}

func TestMpost_by_a_member_without_manage_messages_is_refused(t *testing.T) {
	s, recorder := moderationSession(t)

	PostToChannel(s, moderatorCommand("member-1", generalChannel, modGuild, "mpost <#"+lockedChannel+"> hello"))

	if len(recorder.posts[lockedChannel]) != 0 {
		t.Fatalf("expected nothing posted for a member, got %#v", recorder.posts[lockedChannel])
	}
	if refusal := lastPost(recorder, generalChannel); refusal == nil || refusal.Content != notAModerator {
		t.Fatalf("expected a refusal where the command was written, got %#v", recorder.posts)
	}
}

func TestMpost_by_a_member_with_manage_messages_posts_and_pings_only_people(t *testing.T) {
	s, recorder := moderationSession(t)

	PostToChannel(s, moderatorCommand("mod-1", lockedChannel, modGuild, "mpost <#"+generalChannel+"> hello @everyone"))

	post := lastPost(recorder, generalChannel)
	if post == nil || post.Content != "hello @everyone" {
		t.Fatalf("expected the post in the target channel, got %#v", recorder.posts)
	}
	if post.AllowedMentions == nil || len(post.AllowedMentions.Parse) != 1 || post.AllowedMentions.Parse[0] != discordgo.AllowedMentionTypeUsers {
		t.Fatalf("expected only people to be pingable without Mention Everyone, got %#v", post.AllowedMentions)
	}
}

func TestMpost_by_a_member_with_mention_everyone_still_pings_no_one_with_everyone(t *testing.T) {
	s, recorder := moderationSession(t)

	PostToChannel(s, moderatorCommand("announcer-1", generalChannel, modGuild, "mpost <#"+generalChannel+"> hello @everyone @here"))

	post := lastPost(recorder, generalChannel)
	if post == nil || post.Content != "hello @everyone @here" || post.AllowedMentions == nil {
		t.Fatalf("expected a post, got %#v", recorder.posts)
	}
	for _, kind := range post.AllowedMentions.Parse {
		if kind == discordgo.AllowedMentionTypeEveryone || kind == discordgo.AllowedMentionTypeRoles {
			t.Fatalf("expected @everyone, @here and roles never to ping, got %#v", post.AllowedMentions)
		}
	}
	if len(post.AllowedMentions.Roles) != 0 {
		t.Fatalf("expected no role to be pingable, got %#v", post.AllowedMentions)
	}
}

func TestMpost_is_refused_where_the_channel_takes_manage_messages_away(t *testing.T) {
	s, recorder := moderationSession(t)

	PostToChannel(s, moderatorCommand("mod-1", generalChannel, modGuild, "mpost <#"+lockedChannel+"> hello"))

	if len(recorder.posts[lockedChannel]) != 0 {
		t.Fatalf("expected the channel's own permissions to apply, got %#v", recorder.posts[lockedChannel])
	}
	assertRefused(t, recorder, generalChannel)
}

func TestMpost_by_a_configured_moderator_role_without_manage_messages_is_refused(t *testing.T) {
	t.Setenv(moderatorRolesEnv, "role-unrelated, "+trustedRole)
	s, recorder := moderationSession(t)

	PostToChannel(s, moderatorCommand("trusted-1", generalChannel, modGuild, "mpost <#"+lockedChannel+"> hello"))

	if len(recorder.posts[lockedChannel]) != 0 {
		t.Fatalf("expected a configured role without Manage Messages to post nothing, got %#v", recorder.posts[lockedChannel])
	}
	assertRefused(t, recorder, generalChannel)
}

func TestMdelete_by_a_configured_moderator_role_without_manage_messages_deletes_nothing(t *testing.T) {
	t.Setenv(moderatorRolesEnv, trustedRole)
	s, recorder := moderationSession(t)

	DeleteMessages(s, moderatorCommand("trusted-1", generalChannel, modGuild, "mdelete 3"))

	if len(recorder.listed) != 0 || len(recorder.deletes) != 0 {
		t.Fatalf("expected nothing read or deleted for a configured role without Manage Messages, listed=%v deleted=%v", recorder.listed, recorder.deletes)
	}
	assertRefused(t, recorder, generalChannel)
}

func TestModerator_roles_do_not_lock_out_members_with_manage_messages(t *testing.T) {
	t.Setenv(moderatorRolesEnv, announcerRole)
	s, recorder := moderationSession(t)

	DeleteMessages(s, moderatorCommand("mod-1", generalChannel, modGuild, "mdelete 3"))
	if len(recorder.listed) != 1 {
		t.Fatalf("expected Manage Messages to be enough whatever MODERATOR_ROLES lists, listed=%v posts=%#v", recorder.listed, recorder.posts)
	}

	PostToChannel(s, moderatorCommand("mod-1", generalChannel, modGuild, "mpost <#"+generalChannel+"> hello"))
	if post := lastPost(recorder, generalChannel); post == nil || post.Content != "hello" {
		t.Fatalf("expected Manage Messages to be enough to post whatever MODERATOR_ROLES lists, got %#v", recorder.posts)
	}
}

func TestMpost_from_a_direct_message_is_refused(t *testing.T) {
	s, recorder := moderationSession(t)

	PostToChannel(s, moderatorCommand("mod-1", "dm-1", "", "mpost <#"+generalChannel+"> hello"))

	if len(recorder.posts[generalChannel]) != 0 {
		t.Fatalf("expected nothing posted from a direct message, got %#v", recorder.posts[generalChannel])
	}
	assertRefused(t, recorder, "dm-1")
}

func TestMpost_into_another_server_is_refused(t *testing.T) {
	s, recorder := moderationSession(t)

	PostToChannel(s, moderatorCommand("announcer-1", generalChannel, modGuild, "mpost <#"+elsewhere+"> hello"))

	if len(recorder.posts[elsewhere]) != 0 {
		t.Fatalf("expected nothing posted in another server, got %#v", recorder.posts[elsewhere])
	}
	assertRefused(t, recorder, generalChannel)
}

func TestMpost_is_refused_whatever_allowed_roles_says(t *testing.T) {
	saved := allowedRoles
	allowedRoles = map[string]struct{}{helperRole: {}}
	t.Cleanup(func() { allowedRoles = saved })
	s, recorder := moderationSession(t)

	BotMention(s, moderatorCommand("member-1", generalChannel, modGuild, "mpost <#"+lockedChannel+"> hello"))

	if len(recorder.posts[lockedChannel]) != 0 {
		t.Fatalf("expected a role allowed to talk to the bot not to be a moderator, got %#v", recorder.posts[lockedChannel])
	}
	if refusal := lastPost(recorder, generalChannel); refusal == nil || refusal.Content != notAModerator {
		t.Fatalf("expected a refusal through the mention dispatch, got %#v", recorder.posts)
	}
}

func TestMdelete_by_a_member_without_manage_messages_deletes_nothing(t *testing.T) {
	s, recorder := moderationSession(t)

	DeleteMessages(s, moderatorCommand("member-1", generalChannel, modGuild, "mdelete 3"))

	if len(recorder.listed) != 0 || len(recorder.deletes) != 0 {
		t.Fatalf("expected nothing read or deleted for a member, listed=%v deleted=%v", recorder.listed, recorder.deletes)
	}
	if refusal := lastPost(recorder, generalChannel); refusal == nil || refusal.Content != notAModerator {
		t.Fatalf("expected a refusal, got %#v", recorder.posts)
	}
}

func TestMdelete_by_a_moderator_caps_at_100_and_reports_what_it_deleted(t *testing.T) {
	s, recorder := moderationSession(t)

	DeleteMessages(s, moderatorCommand("mod-1", generalChannel, modGuild, "mdelete 500"))

	if len(recorder.listed) != 1 || recorder.listed[0] != generalChannel+"?limit=100" {
		t.Fatalf("expected one listing of at most 100 messages, got %v", recorder.listed)
	}
	if len(recorder.deletes) != 2 {
		t.Fatalf("expected the two deletable messages deleted, got %v", recorder.deletes)
	}
	if report := lastPost(recorder, generalChannel); report == nil || !strings.HasPrefix(report.Content, "Deleted 2 messages.") {
		t.Fatalf("expected the real count reported, got %#v", recorder.posts)
	}
}

func TestMdelete_from_a_direct_message_is_refused(t *testing.T) {
	s, recorder := moderationSession(t)

	DeleteMessages(s, moderatorCommand("mod-1", "dm-1", "", "mdelete 3"))

	if len(recorder.listed) != 0 || len(recorder.deletes) != 0 {
		t.Fatalf("expected nothing read or deleted from a direct message, listed=%v deleted=%v", recorder.listed, recorder.deletes)
	}
	assertRefused(t, recorder, "dm-1")
}

func TestMdelete_in_a_thread_uses_the_permissions_of_its_channel(t *testing.T) {
	s, recorder := moderationSession(t)

	DeleteMessages(s, moderatorCommand("mod-1", threadChannel, modGuild, "mdelete 2"))

	if len(recorder.deletes) != 0 {
		t.Fatalf("expected the locked channel's permissions to apply in its thread, got %v", recorder.deletes)
	}
	assertRefused(t, recorder, threadChannel)
}

func assertRefused(t *testing.T, recorder *moderationRecorder, channelID string) {
	t.Helper()
	if refusal := lastPost(recorder, channelID); refusal == nil || refusal.Content != notAModerator {
		t.Fatalf("expected a refusal in %s, got %#v", channelID, recorder.posts)
	}
}

func TestModerator_commands_work_for_the_server_owner(t *testing.T) {
	s, recorder := moderationSession(t)
	m := moderatorCommand("owner-1", generalChannel, modGuild, "mdelete 1")
	if err := s.State.MemberAdd(&discordgo.Member{GuildID: modGuild, User: &discordgo.User{ID: "owner-1"}}); err != nil {
		t.Fatalf("add owner: %v", err)
	}

	DeleteMessages(s, m)

	if len(recorder.listed) != 1 {
		t.Fatalf("expected the server owner to be allowed, got %v", recorder.listed)
	}
}

func TestModerator_roles_do_not_lock_out_the_server_owner(t *testing.T) {
	t.Setenv(moderatorRolesEnv, announcerRole)
	s, recorder := moderationSession(t)
	if err := s.State.MemberAdd(&discordgo.Member{GuildID: modGuild, User: &discordgo.User{ID: "owner-1"}}); err != nil {
		t.Fatalf("add owner: %v", err)
	}

	DeleteMessages(s, moderatorCommand("owner-1", generalChannel, modGuild, "mdelete 1"))

	if len(recorder.listed) != 1 {
		t.Fatalf("expected the server owner to be allowed without a listed role, got %v", recorder.listed)
	}
}
