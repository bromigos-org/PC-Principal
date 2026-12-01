package vent

import (
	"testing"

	"github.com/bwmarrin/discordgo"
)

const botID = "bot-1"

func ventChannels() map[string]*discordgo.Channel {
	return map[string]*discordgo.Channel{
		"forum-1":       {ID: "forum-1", Name: ForumName, Type: discordgo.ChannelTypeGuildForum},
		"general":       {ID: "general", Name: "general", Type: discordgo.ChannelTypeGuildText},
		"post-member":   {ID: "post-member", Name: "a hard week", ParentID: "forum-1", OwnerID: "member-1", Type: discordgo.ChannelTypeGuildPublicThread},
		"post-bot":      {ID: "post-bot", Name: "a hard week", ParentID: "forum-1", OwnerID: botID, Type: discordgo.ChannelTypeGuildPublicThread},
		"thread-public": {ID: "thread-public", Name: "builds", ParentID: "general", OwnerID: "member-1", Type: discordgo.ChannelTypeGuildPublicThread},
		"orphan-thread": {ID: "orphan-thread", Name: "lost", ParentID: "missing-parent", Type: discordgo.ChannelTypeGuildPublicThread},
	}
}

func TestLocate_places_each_kind_of_channel(t *testing.T) {
	lookup := FromMap(ventChannels())
	cases := map[string]Where{
		"forum-1":       Forum,
		"general":       Elsewhere,
		"post-member":   Post,
		"post-bot":      Post,
		"thread-public": Elsewhere,
		"orphan-thread": Unknown,
		"not-a-channel": Unknown,
	}
	for channelID, want := range cases {
		if got, _ := Locate(lookup, channelID); got != want {
			t.Errorf("Locate(%s) = %v, want %v", channelID, got, want)
		}
	}
}

func TestPrivate_covers_the_forum_its_posts_and_unknown_channels(t *testing.T) {
	for where, want := range map[Where]bool{Elsewhere: false, Forum: true, Post: true, Unknown: true} {
		if where.Private() != want {
			t.Errorf("%v.Private() = %v, want %v", where, where.Private(), want)
		}
	}
}

func TestOwner_reads_who_started_a_post_from_the_thread(t *testing.T) {
	channels := ventChannels()
	if got := Owner(channels["post-bot"], botID); got != ByBot {
		t.Errorf("post started by the bot: got %v", got)
	}
	if got := Owner(channels["post-member"], botID); got != ByMember {
		t.Errorf("post started by a member: got %v", got)
	}
	if got := Owner(&discordgo.Channel{ID: "post-x", ParentID: "forum-1"}, botID); got != OwnerUnknown {
		t.Errorf("post with no owner: got %v", got)
	}
}

func TestWithoutPosts_keeps_the_forum_and_other_channels_but_no_posts(t *testing.T) {
	channels := ventChannels()
	lookup := FromMap(channels)
	all := []*discordgo.Channel{channels["forum-1"], channels["general"], channels["post-member"], channels["post-bot"], channels["thread-public"], channels["orphan-thread"]}

	kept := WithoutPosts(lookup, all)

	var ids []string
	for _, channel := range kept {
		ids = append(ids, channel.ID)
	}
	if len(ids) != 3 || ids[0] != "forum-1" || ids[1] != "general" || ids[2] != "thread-public" {
		t.Fatalf("expected the forum, general and the public thread only, got %v", ids)
	}
}

func TestIsForum_needs_the_name_and_a_channel_that_is_not_a_thread(t *testing.T) {
	if IsForum(&discordgo.Channel{Name: ForumName, Type: discordgo.ChannelTypeGuildPublicThread}) {
		t.Error("a thread named like the forum is not the forum")
	}
	if IsForum(&discordgo.Channel{Name: "vent", Type: discordgo.ChannelTypeGuildForum}) {
		t.Error("a forum with another name is not the vent forum")
	}
	if !IsForum(&discordgo.Channel{Name: ForumName, Type: discordgo.ChannelTypeGuildForum}) {
		t.Error("the vent forum was not recognised")
	}
}
