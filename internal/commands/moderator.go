package commands

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/bwmarrin/discordgo"
)

func init() {
	register("mpost", "@PC-Principal mpost #channel <message>", "Post a message to a channel as the bot. Moderators only.", PostToChannel)
}

var channelMention = regexp.MustCompile(`<#(\d+)>`)

// PostToChannel posts a message as the bot in another channel of the same
// server. Only a moderator may (see mayModerate), and the post can ping
// @everyone, @here or roles only when its author may do that in that channel.
func PostToChannel(s *discordgo.Session, m *discordgo.MessageCreate) {
	matches := channelMention.FindStringSubmatch(m.Content)
	if len(matches) < 2 {
		s.ChannelMessageSend(m.ChannelID, "Bro, you need to mention a channel. Like: `mpost #channel your message`")
		return
	}
	channelID := matches[1]

	mention := fmt.Sprintf("<#%s>", channelID)
	mentionEnd := strings.Index(m.Content, mention) + len(mention)
	messageContent := strings.TrimSpace(m.Content[mentionEnd:])
	if messageContent == "" {
		s.ChannelMessageSend(m.ChannelID, "Bro, you need to include a message after the channel.")
		return
	}

	if !mayModerate(s, m, channelID) {
		s.ChannelMessageSend(m.ChannelID, notAModerator)
		return
	}

	post := &discordgo.MessageSend{Content: messageContent, AllowedMentions: postMentions(s, m, channelID)}
	if _, err := s.ChannelMessageSendComplex(channelID, post); err != nil {
		fmt.Printf("mpost: error sending message: %v\n", err)
	}
}

// postMentions lets a post ping people it names, and @everyone, @here and
// roles only when its author holds Mention Everyone in that channel.
func postMentions(s *discordgo.Session, m *discordgo.MessageCreate, channelID string) *discordgo.MessageAllowedMentions {
	if channel, err := lookupChannel(s, channelID); err == nil && hasChannelPermission(s, m.Author.ID, channel, discordgo.PermissionMentionEveryone) {
		return &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{
			discordgo.AllowedMentionTypeEveryone,
			discordgo.AllowedMentionTypeRoles,
			discordgo.AllowedMentionTypeUsers,
		}}
	}
	return &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{discordgo.AllowedMentionTypeUsers}}
}
