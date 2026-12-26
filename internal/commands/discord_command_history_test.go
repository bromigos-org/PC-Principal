package commands

import (
	"strings"
	"testing"

	"github.com/bwmarrin/discordgo"
)

// These tests run the Discord command's own history read (fetchContextData,
// which discordDescriber.Scene calls for every mention, conversation and
// thread follow-up) against privateThreadDiscord, the REST stand-in in
// thread_history_guard_test.go that refuses what Discord refuses. That
// stand-in does not serve GET /guilds/{id}/roles; it answers 404 like any
// unserved route, and fetchContextData treats a failed roles read as no
// roles, as it always has.

const fakeMessageID = "1300000000000000020"

func messageIn(channelID, authorID string) *discordgo.MessageCreate {
	return &discordgo.MessageCreate{Message: &discordgo.Message{
		ID:        fakeMessageID,
		ChannelID: channelID,
		GuildID:   fakeGuildID,
		Content:   "<@" + fakeBotID + "> what was said here?",
		Author:    &discordgo.User{ID: authorID, Username: "asker"},
	}}
}

func assertNoCommandHistoryRead(t *testing.T, discord *privateThreadDiscord, data contextData) {
	t.Helper()
	if len(data.recentMessages) != 0 {
		t.Fatalf("expected no thread history in the command's context, got %#v", data.recentMessages)
	}
	if n := discord.historyRequests(); n != 0 {
		t.Fatalf("expected the command to send no history request, got %d in %v", n, discord.requests)
	}
}

func TestDiscordCommandHistory_refuses_a_member_without_read_access(t *testing.T) {
	// Given: the parent channel hides its history from @everyone, and the
	// bot keeps its own access through a member overwrite.
	discord := newPrivateThreadDiscord(t)
	discord.parentOverride = []*discordgo.PermissionOverwrite{
		{ID: fakeGuildID, Type: discordgo.PermissionOverwriteTypeRole, Deny: discordgo.PermissionReadMessageHistory},
		{ID: fakeBotID, Type: discordgo.PermissionOverwriteTypeMember, Allow: discordgo.PermissionReadMessageHistory},
	}
	s := discord.session()

	// When
	data := fetchContextData(s, messageIn(fakeThreadID, fakeRequesterID), "what was said here?")

	// Then
	assertNoCommandHistoryRead(t, discord, data)
	if !hasRequest(discord, "GET /guilds/"+fakeGuildID+"/members/"+fakeRequesterID) {
		t.Fatalf("expected the guard to read the member before refusing, got %v", discord.requests)
	}
}

func TestDiscordCommandHistory_refuses_a_member_not_in_the_private_thread(t *testing.T) {
	// Given
	discord := newPrivateThreadDiscord(t)
	discord.threadMembers[fakeRequesterID] = false
	s := discord.session()

	// When
	data := fetchContextData(s, messageIn(fakeThreadID, fakeRequesterID), "what was said here?")

	// Then
	assertNoCommandHistoryRead(t, discord, data)
	if !hasRequest(discord, "GET /channels/"+fakeThreadID+"/thread-members/"+fakeRequesterID) {
		t.Fatalf("expected the guard to ask Discord for thread membership, got %v", discord.requests)
	}
}

func TestDiscordCommandHistory_refuses_when_discord_denies_the_bot_the_thread(t *testing.T) {
	// Given: the bot was never added to the private thread and cannot
	// manage threads, so Discord answers 403 Missing Access.
	discord := newPrivateThreadDiscord(t)
	discord.threadMembers[fakeBotID] = false
	s := discord.session()

	// When
	data := fetchContextData(s, messageIn(fakeThreadID, fakeRequesterID), "what was said here?")

	// Then
	assertNoCommandHistoryRead(t, discord, data)
}

func TestDiscordCommandHistory_reads_a_private_thread_for_an_invited_member(t *testing.T) {
	// Given
	discord := newPrivateThreadDiscord(t)
	s := discord.session()

	// When
	data := fetchContextData(s, messageIn(fakeThreadID, fakeRequesterID), "what was said here?")

	// Then
	if len(data.recentMessages) != 1 || data.recentMessages[0].Content != "only for the invited" {
		t.Fatalf("expected the thread's history, got %#v", data.recentMessages)
	}
	membership := indexOfRequest(discord, "GET /channels/"+fakeThreadID+"/thread-members/"+fakeRequesterID)
	history := indexOfRequest(discord, "GET /channels/"+fakeThreadID+"/messages")
	if membership < 0 || history < 0 || membership > history {
		t.Fatalf("expected the membership check before the history read, got %v", discord.requests)
	}
}

func TestDiscordCommandHistory_reads_an_ordinary_channel_without_thread_checks(t *testing.T) {
	// Given
	discord := newPrivateThreadDiscord(t)
	s := discord.session()

	// When
	data := fetchContextData(s, messageIn(fakeParentID, fakeRequesterID), "what was said here?")

	// Then
	if len(data.recentMessages) != 1 {
		t.Fatalf("expected the channel's history, got %#v", data.recentMessages)
	}
	for _, request := range discord.requests {
		if strings.Contains(request, "/thread-members/") || strings.Contains(request, "/members/") {
			t.Fatalf("expected no thread or member checks in an ordinary channel, got %v", discord.requests)
		}
	}
}

func indexOfRequest(d *privateThreadDiscord, request string) int {
	for i, r := range d.requests {
		if strings.HasPrefix(r, request) {
			return i
		}
	}
	return -1
}
