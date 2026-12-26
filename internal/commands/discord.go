package commands

import (
	"context"
	"fmt"
	"strings"

	"github.com/bromigos-org/pc-principal/internal/core"
	"github.com/bwmarrin/discordgo"
)

const (
	discordMessageLimit     = 2000
	discordSafeMessageLimit = 1900
	emptyAssistantResponse  = core.BlankReply
)

// inboundFromMessage turns a Discord message into what the brain sees. The
// message must have an author.
func inboundFromMessage(s *discordgo.Session, m *discordgo.MessageCreate) core.Inbound {
	in := core.Inbound{
		Platform:     core.PlatformDiscord,
		MessageID:    m.ID,
		SpaceID:      m.GuildID,
		RoomID:       m.ChannelID,
		SenderID:     m.Author.ID,
		SenderName:   m.Author.Username,
		Text:         m.Content,
		Direct:       m.GuildID == "",
		Addressed:    mentionsBot(s, m),
		AddressForms: mentionForms(s.State.User.ID),
		Command:      commandWord(m.Content),
	}
	if referenced := m.ReferencedMessage; referenced != nil {
		in.ReplyTo = &core.Reference{MessageID: referenced.ID, FromBot: referencesBot(s, m)}
		if referenced.Author != nil {
			in.ReplyTo.SenderID = referenced.Author.ID
		}
	}
	return in
}

// mentionForms are the two ways Discord writes a mention of a user in the
// text of a message.
func mentionForms(userID string) []string {
	return []string{"<@" + userID + ">", "<@!" + userID + ">"}
}

// commandWord is the second word of a message, in lower case: where a
// command sits in "@PC-Principal ping". It is empty for a message of fewer
// than two words.
func commandWord(content string) string {
	parts := strings.Fields(content)
	if len(parts) < 2 {
		return ""
	}
	return strings.ToLower(parts[1])
}

func mentionConversationText(content string, botID string) (string, bool) {
	return core.AddressedText(content, mentionForms(botID))
}

// recentHistory reads up to limit messages written before m in the channel
// m was written in, for m's author. In a thread it reads them only through
// guardedThreadHistory, so a member who may not read the thread (no View
// Channel or Read Message History on its parent, or not added to a private
// thread without Manage Threads) gets nothing read; the refusal wraps
// errThreadHistoryDenied and fetch is never called. Whether the channel is a
// thread is asked of Discord itself; when that read fails nothing is read. A
// direct message is not a thread and is read as before.
func recentHistory(discord threadAccessReader, fetch threadHistoryFetcher, m *discordgo.MessageCreate, limit int) ([]*discordgo.Message, error) {
	if m.GuildID == "" {
		return fetch(m.ChannelID, limit, m.ID, "", "")
	}
	channel, err := discord.Channel(m.ChannelID)
	if err != nil {
		return nil, fmt.Errorf("read channel %s: %w", m.ChannelID, err)
	}
	if !channel.IsThread() {
		return fetch(m.ChannelID, limit, m.ID, "", "")
	}
	return guardedThreadHistory(discord, fetch, m.ChannelID, m.Author.ID, m.ID, limit)
}

// discordDescriber tells the brain who wrote a Discord message and where,
// looking the names up when the brain asks.
type discordDescriber struct {
	session *discordgo.Session
	message *discordgo.MessageCreate
}

func (d discordDescriber) Sender(context.Context, core.Inbound) string {
	return memberContext(d.session, d.message)
}

func (d discordDescriber) Scene(_ context.Context, _ core.Inbound, said string) string {
	return buildConversationContext(d.session, d.message, fetchContextData(d.session, d.message, said))
}

// discordResponder is how the brain answers in one Discord channel. Cards,
// edits and private answers are not built for Discord.
type discordResponder struct {
	core.TextOnly
	session   *discordgo.Session
	channelID string
	// message is the message being answered. It is nil when the brain
	// speaks in a channel nobody wrote in yet (a thread the bot just made).
	message *discordgo.MessageCreate
}

// respondTo answers a message in the channel it was written in.
func respondTo(s *discordgo.Session, m *discordgo.MessageCreate) discordResponder {
	return discordResponder{session: s, channelID: m.ChannelID, message: m}
}

// Acknowledge reacts to the message with the :PC: emoji.
func (r discordResponder) Acknowledge(context.Context) error {
	if r.message != nil {
		reactPC(r.session, r.message)
	}
	return nil
}

// Reply sends text of any length, split into messages Discord accepts.
func (r discordResponder) Reply(_ context.Context, text string) error {
	return sendDiscordResponse(r.session, r.channelID, text)
}

// Say sends one message as is.
func (r discordResponder) Say(_ context.Context, text string) error {
	_, err := r.session.ChannelMessageSend(r.channelID, text)
	return err
}

func sendDiscordResponse(s *discordgo.Session, channelID string, response string) error {
	for _, chunk := range chunkDiscordMessage(response) {
		msg := &discordgo.MessageSend{
			Content: chunk,
			AllowedMentions: &discordgo.MessageAllowedMentions{
				Parse: []discordgo.AllowedMentionType{
					discordgo.AllowedMentionTypeUsers,
					discordgo.AllowedMentionTypeRoles,
					discordgo.AllowedMentionTypeEveryone,
				},
			},
		}
		if _, err := s.ChannelMessageSendComplex(channelID, msg); err != nil {
			return fmt.Errorf("send Discord message: %w", err)
		}
	}
	return nil
}

// chunkDiscordMessage splits an answer into messages Discord accepts.
func chunkDiscordMessage(response string) []string {
	return core.SplitReply(response, discordSafeMessageLimit)
}
