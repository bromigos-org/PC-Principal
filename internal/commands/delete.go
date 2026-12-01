package commands

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"
)

// maxDelete is the most messages one mdelete removes: Discord lists at most
// 100 messages in one request.
const maxDelete = 100

func init() {
	register("mdelete", "@PC-Principal mdelete <n>", "Delete the last N messages in this channel (at most 100). Moderators only.", DeleteMessages)
}

// DeleteMessages deletes the last n messages in the channel, at most 100.
// Only a moderator may (see mayModerate). It reports how many it deleted.
func DeleteMessages(s *discordgo.Session, m *discordgo.MessageCreate) {
	parts := strings.Fields(m.Content)
	if len(parts) != 3 {
		s.ChannelMessageSend(m.ChannelID, "Bro, usage: `mdelete <number>`")
		return
	}

	numMessages, err := strconv.Atoi(parts[2])
	if err != nil || numMessages < 1 {
		s.ChannelMessageSend(m.ChannelID, "Bro, that's not a valid number.")
		return
	}

	if !mayModerate(s, m, m.ChannelID) {
		s.ChannelMessageSend(m.ChannelID, notAModerator)
		return
	}

	if numMessages > maxDelete {
		numMessages = maxDelete
	}

	messages, err := s.ChannelMessages(m.ChannelID, numMessages, "", "", "")
	if err != nil {
		fmt.Printf("mdelete: error retrieving messages: %v\n", err)
		return
	}

	deleted := 0
	for _, msg := range messages {
		if err := s.ChannelMessageDelete(m.ChannelID, msg.ID); err != nil {
			fmt.Printf("mdelete: error deleting message %s: %v\n", msg.ID, err)
			continue
		}
		deleted++
	}

	s.ChannelMessageSend(m.ChannelID, fmt.Sprintf("Deleted %d messages. Totally clean, bro.", deleted))
}
