package commands

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/bromigos-org/pc-principal/internal/memory"
	"github.com/bwmarrin/discordgo"
)

// The member memory commands: `memory` shows a member, in a DM, what the
// memory service keeps under their user id, and `forget` erases it. Both are
// off unless DISCORD_MEMORY_COMMANDS_ENABLED is true (see run.Init).

const (
	// memoryShowLimit is how many records `memory` lists in one answer.
	memoryShowLimit = 25
	// memoryRecordChars is how much of one record `memory` shows.
	memoryRecordChars = 300

	memoryOff          = "Long-term memory isn't on for me right now, so I have nothing stored about you to show or erase."
	memoryUnreachable  = "I couldn't reach my memory just now. Nothing was changed; try again in a bit."
	forgetNotSetUp     = "Erasing isn't set up for me yet, so nothing was deleted. Ask a server admin to turn it on."
	forgetRefused      = "My memory service wouldn't erase anything just now, so nothing was deleted. Try again in a bit, or ask a server admin."
	memoryDMFailed     = "I couldn't DM you. Open your DMs to this server and ask again: I only answer this privately."
	forgetConfirmWord  = "confirm"
	forgetRequestIDPfx = "discord-forget:"
)

var (
	memberMemoryEnabled bool
	memberMemory        memory.UserRecords
)

func init() {
	registerSwitched("memory", "@PC-Principal memory", "DM you what I remember about you.", ShowMemory, memberMemoryOn)
	registerSwitched("forget", "@PC-Principal forget", "Erase what I remember about you (asks you to confirm first).", ForgetMemory, memberMemoryOn)
}

// ConfigureMemberMemory switches the member memory commands on or off and
// sets the memory service they read and erase through. With enabled false
// or no records they are off: not listed, not run.
func ConfigureMemberMemory(enabled bool, records memory.UserRecords) {
	memberMemoryEnabled = enabled
	memberMemory = records
}

func memberMemoryOn() bool {
	return memberMemoryEnabled && memberMemory != nil
}

// ShowMemory DMs the member the records the memory service keeps under their
// user id in the space the command was written in (the server, or "dm" for
// a direct message). Nothing about them is written in the channel.
func ShowMemory(s *discordgo.Session, m *discordgo.MessageCreate) {
	if !memberMemoryOn() || m.Author == nil {
		return
	}
	scope := conversation().MemoryScope(inboundFromMessage(s, m))
	listing, err := memberMemory.ListMemories(context.Background(), memory.MemoryListRequest{Scope: scope, Page: 1, PageSize: memoryShowLimit})
	var text string
	switch {
	case errors.Is(err, memory.ErrDisabled):
		text = memoryOff
	case err != nil:
		log.Printf("memory command: list for user %s: %v", m.Author.ID, err)
		text = memoryUnreachable
	default:
		text = describeMemories(listing, m.GuildID == "")
	}
	sendPrivately(s, m, text)
}

// describeMemories is the answer to `memory`.
func describeMemories(listing memory.MemoryListResponse, direct bool) string {
	where := "in this server"
	if direct {
		where = "in our DMs"
	}
	if len(listing.Results) == 0 {
		return fmt.Sprintf("I don't have anything stored about you %s.", where)
	}
	total := max(listing.Total, len(listing.Results))
	var sb strings.Builder
	fmt.Fprintf(&sb, "**What I remember about you %s** (%d):\n", where, total)
	for _, record := range listing.Results {
		fmt.Fprintf(&sb, "• %s\n", oneLine(record.Content, memoryRecordChars))
	}
	if more := total - len(listing.Results); more > 0 {
		fmt.Fprintf(&sb, "…and %d more.\n", more)
	}
	sb.WriteString("Say `@PC-Principal forget` to erase what I remember about you.")
	return sb.String()
}

// ForgetMemory erases the records the memory service keeps under the
// member's own user id, in every server and DM of this tenant. Without the
// word "confirm" it only asks the service what would go (a dry run) and asks
// the member to confirm. It never takes a user id from the message: only the
// author's own records can be erased.
func ForgetMemory(s *discordgo.Session, m *discordgo.MessageCreate) {
	if !memberMemoryOn() || m.Author == nil || m.Author.ID == "" {
		return
	}
	parts := strings.Fields(m.Content)
	confirmed := len(parts) >= 3 && strings.EqualFold(parts[2], forgetConfirmWord)
	result, err := memberMemory.PurgeUser(context.Background(), memory.ScopePurgeRequest{
		TenantID:  conversationMemoryTenantID,
		UserID:    m.Author.ID,
		DryRun:    !confirmed,
		RequestID: forgetRequestIDPfx + m.ID,
	})
	var text string
	switch {
	case errors.Is(err, memory.ErrDisabled):
		text = forgetNotSetUp
	case err != nil:
		log.Printf("forget command: purge for user %s (dry run %t): %v", m.Author.ID, !confirmed, err)
		text = forgetRefused
	case !confirmed:
		text = describeForgetPlan(result.Counts)
	default:
		log.Printf("forget command: erased the memories of user %s (request %s%s)", m.Author.ID, forgetRequestIDPfx, m.ID)
		text = describeForgotten(result.Counts)
	}
	sendPrivately(s, m, text)
}

func describeForgetPlan(counts memory.PurgeCounts) string {
	if counts == (memory.PurgeCounts{}) {
		return "I don't have anything stored about you to erase."
	}
	return fmt.Sprintf("I'd erase everything I remember about you, in every server and in our DMs: %s. "+
		"This can't be undone. Say `@PC-Principal forget confirm` to erase it.", countsText(counts))
}

func describeForgotten(counts memory.PurgeCounts) string {
	if counts == (memory.PurgeCounts{}) {
		return "Done. I had nothing stored about you, so nothing was erased."
	}
	return fmt.Sprintf("Done. I erased what I remembered about you: %s.", countsText(counts))
}

func countsText(counts memory.PurgeCounts) string {
	parts := []string{}
	add := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "1 "+one)
		case n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(counts.Messages, "message", "messages")
	add(counts.Facts, "fact", "facts")
	add(counts.Preferences, "preference", "preferences")
	add(counts.Records, "record", "records")
	add(counts.ReasoningTraces, "note of how I answered you", "notes of how I answered you")
	if len(parts) == 0 {
		return "a few links between things I knew"
	}
	return strings.Join(parts, ", ")
}

// oneLine puts text on one line and cuts it to at most limit characters.
func oneLine(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

// sendPrivately DMs the author the text, split into messages Discord accepts.
// It pings no one: remembered text may name people. When the DM cannot be
// sent, the channel is told so, and nothing of the text.
func sendPrivately(s *discordgo.Session, m *discordgo.MessageCreate, text string) {
	channel, err := s.UserChannelCreate(m.Author.ID)
	if err == nil {
		for _, chunk := range chunkDiscordMessage(text) {
			if _, err = s.ChannelMessageSendComplex(channel.ID, &discordgo.MessageSend{
				Content:         chunk,
				AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
			}); err != nil {
				break
			}
		}
	}
	if err != nil {
		log.Printf("member memory: DM to user %s: %v", m.Author.ID, err)
		if m.GuildID != "" {
			s.ChannelMessageSend(m.ChannelID, memoryDMFailed)
		}
	}
}
