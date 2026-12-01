package commands

import (
	"os"
	"strings"

	"github.com/bwmarrin/discordgo"
)

// moderatorRolesEnv names the setting that lists, by role ID and separated by
// commas, the roles whose members may use the moderator commands in any
// channel of the server. Everyone else needs Discord's Manage Messages
// permission in the channel the command acts on. ALLOWED_ROLES does not
// count: it only says who the bot talks to.
const moderatorRolesEnv = "MODERATOR_ROLES"

const notAModerator = "Bro, only moderators can do that."

// moderatorRoles reads MODERATOR_ROLES each time, so the setting works from
// the environment and from .env alike.
func moderatorRoles() map[string]struct{} {
	roles := map[string]struct{}{}
	for _, id := range strings.Split(os.Getenv(moderatorRolesEnv), ",") {
		if id = strings.TrimSpace(id); id != "" {
			roles[id] = struct{}{}
		}
	}
	return roles
}

// mayModerate reports whether the author of m may have the bot moderate
// messages in channelID: post there as the bot, or delete messages there.
//
// The author must hold a role listed in MODERATOR_ROLES, or Discord must give
// them Manage Messages in that channel (in a thread, in the channel it belongs
// to). The channel must be in the server the command was written in. A direct
// message never qualifies, and anything that cannot be looked up refuses.
func mayModerate(s *discordgo.Session, m *discordgo.MessageCreate, channelID string) bool {
	if s == nil || m == nil || m.Message == nil || m.Author == nil || m.GuildID == "" || channelID == "" {
		return false
	}
	channel, err := lookupChannel(s, channelID)
	if err != nil || channel == nil || channel.GuildID != m.GuildID {
		return false
	}
	if m.Member != nil {
		allowed := moderatorRoles()
		for _, role := range m.Member.Roles {
			if _, ok := allowed[role]; ok {
				return true
			}
		}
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
