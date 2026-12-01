package backfill

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bromigos-org/pc-principal/internal/vent"
	"github.com/bwmarrin/discordgo"
)

func TestWorker_Run_never_backfills_the_vent_forums_posts(t *testing.T) {
	// Given
	discord := newFakeDiscordClient()
	discord.guilds = []*discordgo.UserGuild{{ID: "guild-1"}}
	discord.channels["guild-1"] = []*discordgo.Channel{
		{ID: "channel-1", GuildID: "guild-1", Name: "general", Type: discordgo.ChannelTypeGuildText},
		{ID: "forum-1", GuildID: "guild-1", Name: vent.ForumName, Type: discordgo.ChannelTypeGuildForum},
	}
	discord.threads["guild-1"] = []*discordgo.Channel{
		{ID: "post-1", GuildID: "guild-1", Name: "a hard week", ParentID: "forum-1", OwnerID: "bot-1", Type: discordgo.ChannelTypeGuildPublicThread},
		{ID: "thread-1", GuildID: "guild-1", Name: "builds", ParentID: "channel-1", Type: discordgo.ChannelTypeGuildPublicThread},
	}
	discord.messages["post-1"] = [][]*discordgo.Message{{messageInChannel("post-1", "vent-reply-1")}}
	discord.messages["thread-1"] = [][]*discordgo.Message{{messageInChannel("thread-1", "m-1")}}
	memoryClient := &fakeMemoryClient{}
	worker := NewWorker(WorkerDeps{Discord: discord, Memory: memoryClient, Cursors: newFakeCursorStore()}, Config{Enabled: true, TenantID: "tenant-1", AgentID: "agent-1", MaxChannelsPerRun: 10, MaxMessagesPerChannel: 10, MemoryBatchSize: 50})

	// When
	if _, err := worker.Run(context.Background()); err != nil {
		t.Fatalf("run backfill: %v", err)
	}

	// Then
	for _, call := range discord.messageCalls {
		if call.channelID == "post-1" {
			t.Fatal("expected the vent forum's post never to be read for history")
		}
	}
	raw, err := json.Marshal(memoryClient.events())
	if err != nil {
		t.Fatalf("encode events: %v", err)
	}
	for _, secret := range []string{"post-1", "a hard week", "vent-reply-1"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("a vent post reached memory through backfill: %q in %s", secret, raw)
		}
	}
	if !strings.Contains(string(raw), "thread-1") || !strings.Contains(string(raw), "forum-1") {
		t.Fatalf("expected other threads and the forum itself to be backfilled, got %s", raw)
	}
}
