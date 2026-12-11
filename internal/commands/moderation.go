package commands

import "github.com/bwmarrin/discordgo"

const notAModerator = "Bro, only moderators can do that."

// mayModerate reports whether the author of m may have the bot moderate
// messages in channelID: post there as the bot, or delete messages there.
//
// Discord must give the author Manage Messages in that channel (in a thread,
// in the channel it belongs to), and that is enough; the server owner always
// has it. No role stands in for it: MODERATOR_ROLES is no longer read, and a
// role in ALLOWED_ROLES makes no one a moderator. But when ALLOWED_ROLES is
// set, BotMention drops a mention from an author who holds none of those
// roles before any command runs (messages.go), so that author gets no mpost,
// no mdelete and no refusal, even with Manage Messages. The channel must be
// in the server the command was written in. A direct message never
// qualifies, and anything that cannot be looked up refuses. README.md, "Where
// the guide is backed in the code", lists the lines that show all this.
func mayModerate(s *discordgo.Session, m *discordgo.MessageCreate, channelID string) bool {
	if s == nil || m == nil || m.Message == nil || m.Author == nil || m.GuildID == "" || channelID == "" {
		return false
	}
	channel, err := lookupChannel(s, channelID)
	if err != nil || channel == nil || channel.GuildID != m.GuildID {
		return false
	}
	return hasChannelPermission(s, m.Author.ID, channel, discordgo.PermissionManageMessages)
}

// hasChannelPermission reports whether Discord gives userID the permission in
// channel. For a thread, Discord applies the permissions of the channel the
// thread belongs to.
func hasChannelPermission(s *discordgo.Session, userID string, channel *discordgo.Channel, permission int64) bool {
	permissionChannel := channel.ID
	if channel.IsThread() && channel.ParentID != "" {
		permissionChannel = channel.ParentID
	}
	permissions, err := s.UserChannelPermissions(userID, permissionChannel)
	if err != nil {
		return false
	}
	return permissions&permission == permission
}

// lookupChannel finds a channel in the session's state first and asks Discord
// only when the state does not have it.
func lookupChannel(s *discordgo.Session, channelID string) (*discordgo.Channel, error) {
	if s.State != nil {
		if channel, err := s.State.Channel(channelID); err == nil {
			return channel, nil
		}
	}
	return s.Channel(channelID)
}
