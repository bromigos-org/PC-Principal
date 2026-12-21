package commands

import (
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Discord gives the guild owner and any member holding Administrator every
// permission, Manage Threads included, so they read private threads without
// being added to them (https://discord.com/developers/docs/topics/permissions,
// "Permission Hierarchy" and "Permission Overwrites": "if a member has the
// ADMINISTRATOR permission, they have all permissions").

// fakeOwnerID is the owner id privateThreadDiscord's guild route answers with.
const fakeOwnerID = "1300000000000000016"

func assertUninvitedHistoryRead(t *testing.T, discord *privateThreadDiscord, fetcher *countingFetcher, messages []*discordgo.Message, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("expected history without an invitation, got %v", err)
	}
	if len(messages) != 1 || messages[0].Content != "only for the invited" {
		t.Fatalf("expected the thread's message, got %#v", messages)
	}
	if fetcher.calls != 1 {
		t.Fatalf("expected one history fetch, got %d", fetcher.calls)
	}
	for _, request := range discord.requests {
		if strings.Contains(request, "/thread-members/") {
			t.Fatalf("expected no thread-member request, got %q in %v", request, discord.requests)
		}
	}
}

func TestThreadHistoryGuard_lets_an_uninvited_administrator_read_a_private_thread(t *testing.T) {
	// Given: Administrator is the role's only permission, and the requester
	// is not a member of the private thread.
	discord := newPrivateThreadDiscord(t)
	discord.roles = []*discordgo.Role{{ID: "1300000000000000017", Name: "admin", Permissions: discordgo.PermissionAdministrator}}
	discord.members[fakeRequesterID] = []string{"1300000000000000017"}
	delete(discord.threadMembers, fakeRequesterID)
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertUninvitedHistoryRead(t, discord, fetcher, messages, err)
}

func TestThreadHistoryGuard_lets_the_uninvited_owner_read_a_private_thread(t *testing.T) {
	// Given: the owner holds no roles, @everyone lacks Manage Threads, and
	// the owner is not a member of the private thread.
	discord := newPrivateThreadDiscord(t)
	discord.members[fakeOwnerID] = nil
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeOwnerID, historyBeforeID, recentMessageLimit)

	// Then
	assertUninvitedHistoryRead(t, discord, fetcher, messages, err)
}

func TestThreadHistoryGuard_still_asks_an_uninvited_non_administrator_for_membership(t *testing.T) {
	// Given: a role holding the library's known permissions except
	// Administrator and Manage Threads. The guard still asks Discord about
	// thread membership and gets 404 Unknown Member.
	discord := newPrivateThreadDiscord(t)
	almostAll := int64(discordgo.PermissionAll) &^ (discordgo.PermissionAdministrator | discordgo.PermissionManageThreads)
	discord.roles = []*discordgo.Role{{ID: "1300000000000000017", Name: "almost-admin", Permissions: almostAll}}
	discord.members[fakeRequesterID] = []string{"1300000000000000017"}
	delete(discord.threadMembers, fakeRequesterID)
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertNoHistoryRead(t, discord, fetcher, messages, err)
	asked := false
	for _, request := range discord.requests {
		if request == "GET /channels/"+fakeThreadID+"/thread-members/"+fakeRequesterID {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("expected the guard to ask Discord about thread membership, got %v", discord.requests)
	}
}

func TestThreadHistoryGuard_ignores_administrator_granted_by_a_channel_overwrite(t *testing.T) {
	// Given: the requester holds no role with Administrator, and the parent
	// channel's member overwrite allows the Administrator bit. Discord's
	// pseudo-code (https://discord.com/developers/docs/topics/permissions,
	// "Permission Overwrites", read 2026-12-20, API v10) returns all
	// permissions only when compute_base_permissions finds Administrator on
	// the member's roles; overwrites apply afterwards and never make a member
	// an administrator. So the guard must still ask about thread membership,
	// and Discord answers 404 Unknown Member because the member was not
	// invited.
	discord := newPrivateThreadDiscord(t)
	discord.parentOverride = []*discordgo.PermissionOverwrite{{ID: fakeRequesterID, Type: discordgo.PermissionOverwriteTypeMember, Allow: discordgo.PermissionAdministrator}}
	delete(discord.threadMembers, fakeRequesterID)
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertNoHistoryRead(t, discord, fetcher, messages, err)
	asked := false
	for _, request := range discord.requests {
		if request == "GET /channels/"+fakeThreadID+"/thread-members/"+fakeRequesterID {
			asked = true
		}
	}
	if !asked {
		t.Fatalf("expected the guard to ask Discord about thread membership, got %v", discord.requests)
	}
}

func TestThreadHistoryGuard_lets_a_timed_out_uninvited_administrator_read_a_private_thread(t *testing.T) {
	// Given: Discord exempts administrators from a timeout ("Permissions for
	// Timed Out Members"), so a timed-out member whose role grants
	// Administrator keeps every permission, Manage Threads included.
	discord := newPrivateThreadDiscord(t)
	discord.roles = []*discordgo.Role{{ID: "1300000000000000017", Name: "admin", Permissions: discordgo.PermissionAdministrator}}
	discord.members[fakeRequesterID] = []string{"1300000000000000017"}
	delete(discord.threadMembers, fakeRequesterID)
	until := time.Now().Add(time.Hour)
	discord.timeoutUntil = &until
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertUninvitedHistoryRead(t, discord, fetcher, messages, err)
}

func TestChannelPermissions_grants_manage_threads_to_the_owner_and_administrators(t *testing.T) {
	// Given: @everyone holds only View Channel and Read Message History, one
	// role holds Administrator, and the parent channel denies Manage Threads
	// to @everyone. Discord gives the owner and administrators all
	// permissions before overwrites apply ("Permission Overwrites"
	// pseudo-code, API v10), Manage Threads included.
	const adminRoleID = "1300000000000000017"
	guild := &discordgo.Guild{ID: fakeGuildID, OwnerID: fakeOwnerID, Roles: []*discordgo.Role{
		{ID: fakeGuildID, Name: "@everyone", Permissions: threadHistoryReadPermissions},
		{ID: adminRoleID, Name: "admin", Permissions: discordgo.PermissionAdministrator},
	}}
	parent := &discordgo.Channel{ID: fakeParentID, GuildID: fakeGuildID, PermissionOverwrites: []*discordgo.PermissionOverwrite{
		{ID: fakeGuildID, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionManageThreads},
	}}

	for _, tc := range []struct {
		name   string
		userID string
		roles  []string
		want   bool
	}{
		{name: "owner without roles", userID: fakeOwnerID, want: true},
		{name: "role administrator", userID: fakeRequesterID, roles: []string{adminRoleID}, want: true},
		{name: "member without administrator", userID: fakeRequesterID, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// When
			permissions := channelPermissions(guild, parent, tc.userID, tc.roles)

			// Then
			if got := permissions&discordgo.PermissionManageThreads != 0; got != tc.want {
				t.Fatalf("Manage Threads granted = %v, want %v (permissions %b)", got, tc.want, permissions)
			}
		})
	}
}

func TestChannelPermissions_limits_implicit_privileges_to_thread_history(t *testing.T) {
	const adminRoleID = "1300000000000000017"
	guild := &discordgo.Guild{ID: fakeGuildID, OwnerID: fakeOwnerID, Roles: []*discordgo.Role{
		{ID: adminRoleID, Permissions: discordgo.PermissionAdministrator},
	}}
	parent := &discordgo.Channel{ID: fakeParentID, GuildID: fakeGuildID}
	want := int64(discordgo.PermissionViewChannel | discordgo.PermissionReadMessageHistory |
		discordgo.PermissionManageThreads | discordgo.PermissionAdministrator)
	for _, tc := range []struct {
		name   string
		userID string
		roles  []string
	}{
		{name: "owner", userID: fakeOwnerID},
		{name: "administrator", userID: fakeRequesterID, roles: []string{adminRoleID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := channelPermissions(guild, parent, tc.userID, tc.roles)
			if got&discordgo.PermissionManageWebhooks != 0 {
				t.Error("reading private-thread history must not grant Manage Webhooks")
			}
			if got != want {
				t.Fatalf("implicit history permissions = %#x, want %#x", got, want)
			}
		})
	}
}
