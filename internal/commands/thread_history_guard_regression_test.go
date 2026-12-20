package commands

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
)

// Regression tests for the private-thread pre-read guard (PC-Principal#80).
// They drive guardedThreadHistory against the REST stand-in in
// thread_history_guard_test.go (privateThreadDiscord), which serves Discord's
// documented answers and refuses what Discord refuses; its citations are
// there. These cases add the permission paths that file does not reach:
// access given or taken by roles, by Administrator and under a timeout, and
// Discord refusing the bot through the parent channel's View Channel.

const regressionRoleID = "1300000000000000018"

func TestThreadHistoryGuardRegression_reads_history_for_requesters_with_read_access(t *testing.T) {
	cases := map[string]struct {
		setup          func(d *privateThreadDiscord)
		wantMembership bool
		skipMembership bool // Membership read not asserted for this case.
	}{
		"invited member with @everyone's access": {
			setup:          func(d *privateThreadDiscord) {},
			wantMembership: true,
		},
		"Read Message History given by a role": {
			setup: func(d *privateThreadDiscord) {
				d.everyonePerms = discordgo.PermissionViewChannel | discordgo.PermissionSendMessages
				d.roles = []*discordgo.Role{{ID: regressionRoleID, Name: "reader", Permissions: discordgo.PermissionReadMessageHistory}}
				d.members[fakeRequesterID] = []string{regressionRoleID}
				d.parentOverride = []*discordgo.PermissionOverwrite{
					{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Allow: discordgo.PermissionReadMessageHistory},
				}
			},
			wantMembership: true,
		},
		// Invited, since the guard still asks an Administrator for
		// membership (discordgo's PermissionAll lacks Manage Threads); this
		// case checks only that Administrator beats the parent's denies.
		"Administrator overrides the parent's denies": {
			skipMembership: true,
			setup: func(d *privateThreadDiscord) {
				d.roles = []*discordgo.Role{{ID: regressionRoleID, Name: "admin", Permissions: discordgo.PermissionAdministrator}}
				d.members[fakeRequesterID] = []string{regressionRoleID}
				d.parentOverride = []*discordgo.PermissionOverwrite{
					{ID: fakeGuildID, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionViewChannel | discordgo.PermissionReadMessageHistory},
					{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Allow: discordgo.PermissionViewChannel | discordgo.PermissionReadMessageHistory},
				}
			},
		},
		"invited member under a timeout keeps reading": {
			setup: func(d *privateThreadDiscord) {
				until := time.Now().Add(time.Hour)
				d.timeoutUntil = &until
			},
			wantMembership: true,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			// Given
			discord := newPrivateThreadDiscord(t)
			tc.setup(discord)
			s := discord.session()
			fetcher := &countingFetcher{session: s}

			// When
			messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

			// Then
			if err != nil {
				t.Fatalf("expected history for a requester with read access, got %v", err)
			}
			if len(messages) != 1 || messages[0].Content != "only for the invited" {
				t.Fatalf("expected the thread's message, got %#v", messages)
			}
			if fetcher.calls != 1 || discord.historyRequests() != 1 {
				t.Fatalf("expected exactly one history fetch, got %d fetcher calls and %d history requests", fetcher.calls, discord.historyRequests())
			}
			last := discord.requests[len(discord.requests)-1]
			if !strings.HasPrefix(last, "GET /channels/"+fakeThreadID+"/messages") {
				t.Fatalf("expected the history read to come after every access read, got %v", discord.requests)
			}
			if got := hasRequest(discord, "GET /channels/"+fakeThreadID+"/thread-members/"+fakeRequesterID); !tc.skipMembership && got != tc.wantMembership {
				t.Fatalf("private-thread membership read = %t, want %t, in %v", got, tc.wantMembership, discord.requests)
			}
		})
	}
}

func TestThreadHistoryGuardRegression_refuses_requesters_without_read_access(t *testing.T) {
	botReads := &discordgo.PermissionOverwrite{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Allow: discordgo.PermissionViewChannel | discordgo.PermissionReadMessageHistory}
	cases := map[string]func(d *privateThreadDiscord){
		"a role overwrite on the parent denies View Channel": func(d *privateThreadDiscord) {
			d.roles = []*discordgo.Role{{ID: regressionRoleID, Name: "muted"}}
			d.members[fakeRequesterID] = []string{regressionRoleID}
			d.parentOverride = []*discordgo.PermissionOverwrite{
				{ID: regressionRoleID, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionViewChannel},
			}
		},
		"the member's own deny beats a role's allow": func(d *privateThreadDiscord) {
			d.roles = []*discordgo.Role{{ID: regressionRoleID, Name: "reader"}}
			d.members[fakeRequesterID] = []string{regressionRoleID}
			d.parentOverride = []*discordgo.PermissionOverwrite{
				{ID: fakeGuildID, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionReadMessageHistory},
				{ID: regressionRoleID, Type: discordgo.PermissionOverwriteTypeRole, Allow: discordgo.PermissionReadMessageHistory},
				{ID: fakeRequesterID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionReadMessageHistory},
				botReads,
			}
		},
		"@everyone holds no Read Message History and nothing grants it": func(d *privateThreadDiscord) {
			d.everyonePerms = discordgo.PermissionViewChannel | discordgo.PermissionSendMessages
			d.parentOverride = []*discordgo.PermissionOverwrite{botReads}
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
			if !strings.Contains(err.Error(), "lacks View Channel or Read Message History") {
				t.Fatalf("expected the refusal to be the requester's permissions, got %v", err)
			}
			if hasRequest(discord, "GET /channels/"+fakeThreadID+"/thread-members/"+fakeRequesterID) {
				t.Fatalf("expected no membership read after the permission refusal, got %v", discord.requests)
			}
		})
	}
}

func TestThreadHistoryGuardRegression_refuses_when_discord_denies_the_bot_view_channel(t *testing.T) {
	// Given: the bot's own overwrite on the parent takes View Channel away,
	// so Discord answers the thread read with 403 Missing Access.
	discord := newPrivateThreadDiscord(t)
	discord.parentOverride = []*discordgo.PermissionOverwrite{
		{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Deny: discordgo.PermissionViewChannel},
	}
	s := discord.session()
	fetcher := &countingFetcher{session: s}

	// When
	messages, err := guardedThreadHistory(s, fetcher.fetch, fakeThreadID, fakeRequesterID, historyBeforeID, recentMessageLimit)

	// Then
	assertNoHistoryRead(t, discord, fetcher, messages, err)
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) || restErr.Response.StatusCode != http.StatusForbidden ||
		restErr.Message == nil || restErr.Message.Code != discordgo.ErrCodeMissingAccess {
		t.Fatalf("expected Discord's 403 Missing Access to be kept in the error, got %v", err)
	}
	if want := []string{"GET /channels/" + fakeThreadID}; strings.Join(discord.requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("expected the guard to stop at the refused thread read, got %v", discord.requests)
	}
}

func hasRequest(d *privateThreadDiscord, request string) bool {
	for _, r := range d.requests {
		if r == request {
			return true
		}
	}
	return false
}
