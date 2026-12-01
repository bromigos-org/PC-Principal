package commands

import (
	"log"

	"github.com/bromigos-org/pc-principal/internal/vent"
	"github.com/bwmarrin/discordgo"
)

// noMentions lets a reposted vent message ping nobody, whatever it says.
var noMentions = &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}}

// LocateVent places the channel a message was written in. A direct message is
// never in the vent forum and needs no lookup.
func LocateVent(s *discordgo.Session, m *discordgo.MessageCreate) (vent.Where, *discordgo.Channel) {
	if m == nil || m.Message == nil || m.GuildID == "" {
		return vent.Elsewhere, nil
	}
	return vent.Locate(vent.FromSession(s), m.ChannelID)
}

// VentMessage makes a message in the vent forum anonymous. post is the thread
// it was written in, as LocateVent returned it.
//
// A post a member started is deleted and started again by the bot with the
// same title and text. A reply in a post the bot started is deleted and
// posted again as "Anonymous: ...". Which posts are the bot's is read from
// the forum (the bot owns the threads it started), so it holds after a
// restart. When Discord does not say who started a post, its replies are
// still posted again, and the post itself is never deleted.
func VentMessage(s *discordgo.Session, m *discordgo.MessageCreate, post *discordgo.Channel) {
	if s == nil || s.State == nil || s.State.User == nil || m == nil || m.Author == nil || post == nil {
		return
	}
	if m.Author.ID == s.State.User.ID {
		return
	}
	switch vent.Owner(post, s.State.User.ID) {
	case vent.ByMember:
		repostVentPost(s, m, post)
	case vent.ByBot:
		repostVentReply(s, m)
	default:
		log.Printf("vent: the owner of a post is unknown; reposting the message as a reply")
		repostVentReply(s, m)
	}
}

func repostVentPost(s *discordgo.Session, m *discordgo.MessageCreate, post *discordgo.Channel) {
	if _, err := s.ChannelDelete(post.ID); err != nil {
		log.Printf("vent: could not delete a member's post: %v", err)
		return
	}
	start := discordgo.ThreadStart{Name: post.Name}
	first := discordgo.MessageSend{Content: m.Content, AllowedMentions: noMentions}
	if _, err := s.ForumThreadStartComplex(post.ParentID, &start, &first); err != nil {
		log.Printf("vent: could not post anonymously: %v", err)
	}
}

func repostVentReply(s *discordgo.Session, m *discordgo.MessageCreate) {
	if err := s.ChannelMessageDelete(m.ChannelID, m.ID); err != nil {
		log.Printf("vent: could not delete a reply: %v", err)
		return
	}
	reply := discordgo.MessageSend{Content: "Anonymous: " + m.Content, AllowedMentions: noMentions}
	if _, err := s.ChannelMessageSendComplex(m.ChannelID, &reply); err != nil {
		log.Printf("vent: could not post a reply anonymously: %v", err)
	}
}
