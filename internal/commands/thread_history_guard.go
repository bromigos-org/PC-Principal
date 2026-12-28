package commands

import (
	"fmt"
	"time"

	"github.com/bwmarrin/discordgo"
)

// threadHistoryReadPermissions are what a member needs on a thread's parent
// channel to read the thread's earlier messages. Threads have no permission
// overwrites of their own: Discord takes them from the parent channel.
const threadHistoryReadPermissions = discordgo.PermissionViewChannel | discordgo.PermissionReadMessageHistory

// privilegedThreadHistoryPermissions contains the bits the guard needs for
// reading history, bypassing private-thread membership and exempting guild
// owners and role administrators from timeout restrictions.
const privilegedThreadHistoryPermissions = threadHistoryReadPermissions |
	discordgo.PermissionManageThreads | discordgo.PermissionAdministrator

// threadAccessReader is the set of live Discord reads the guard makes before
// it lets history be fetched. *discordgo.Session satisfies it; each method is
// a REST request, never a read of the gateway's cached state, so the decision
// rests on what Discord says now.
type threadAccessReader interface {
	Channel(channelID string, options ...discordgo.RequestOption) (*discordgo.Channel, error)
	Guild(guildID string, options ...discordgo.RequestOption) (*discordgo.Guild, error)
	GuildMember(guildID, userID string, options ...discordgo.RequestOption) (*discordgo.Member, error)
	ThreadMember(threadID, memberID string, withMember bool, options ...discordgo.RequestOption) (*discordgo.ThreadMember, error)
	User(userID string, options ...discordgo.RequestOption) (*discordgo.User, error)
}

// threadHistoryFetcher has the shape of (*discordgo.Session).ChannelMessages.
type threadHistoryFetcher func(channelID string, limit int, beforeID, afterID, aroundID string, options ...discordgo.RequestOption) ([]*discordgo.Message, error)

// guardedThreadHistory reads a thread's history for requesterID only after
// fresh Discord reads establish the bot's visibility and the requester's read access:
//
//   - the bot: Discord answers GET /channels/{thread} with 403 Missing Access
//     when the bot cannot see the thread; any error there refuses. Discord
//     answers a visible thread's history with an empty list, not a 403, when
//     the bot lacks Read Message History, so the guard also reads the bot's
//     own user (GET /users/@me) and member record and requires View Channel
//     and Read Message History on the parent, computed as for the requester;
//   - the requester: View Channel and Read Message History on the parent
//     channel (guild roles, then the parent's overwrites, as Discord computes
//     them), and, for a private thread, membership of the thread unless they
//     hold Manage Threads.
//
// Any refusal or failed read returns an error wrapping errThreadHistoryDenied
// and never calls fetch. It is not wired into a command yet: PC-Principal#65
// tests the decision on its own and leaves command behaviour unchanged.
func guardedThreadHistory(discord threadAccessReader, fetch threadHistoryFetcher, threadID, requesterID, beforeID string, limit int) ([]*discordgo.Message, error) {
	return fetchAuthorizedThreadHistory(func() (threadHistoryAccess, error) {
		return readThreadHistoryAccess(discord, threadID, requesterID)
	}, func() ([]*discordgo.Message, error) {
		return fetch(threadID, limit, beforeID, "", "")
	})
}

func readThreadHistoryAccess(discord threadAccessReader, threadID, requesterID string) (threadHistoryAccess, error) {
	thread, err := discord.Channel(threadID)
	if err != nil {
		return threadHistoryAccess{}, fmt.Errorf("%w: bot cannot read thread %s: %w", errThreadHistoryDenied, threadID, err)
	}
	if !thread.IsThread() {
		return threadHistoryAccess{}, fmt.Errorf("%w: channel %s is not a thread", errThreadHistoryDenied, threadID)
	}
	parent, err := discord.Channel(thread.ParentID)
	if err != nil {
		return threadHistoryAccess{}, fmt.Errorf("%w: bot cannot read parent channel %s: %w", errThreadHistoryDenied, thread.ParentID, err)
	}
	guild, err := discord.Guild(thread.GuildID)
	if err != nil {
		return threadHistoryAccess{}, fmt.Errorf("%w: cannot read guild %s: %w", errThreadHistoryDenied, thread.GuildID, err)
	}
	bot, err := discord.User("@me")
	if err != nil {
		return threadHistoryAccess{}, fmt.Errorf("%w: cannot read the bot's own user: %w", errThreadHistoryDenied, err)
	}
	botMember, err := discord.GuildMember(guild.ID, bot.ID)
	if err != nil {
		return threadHistoryAccess{}, fmt.Errorf("%w: cannot read bot %s in guild %s: %w", errThreadHistoryDenied, bot.ID, guild.ID, err)
	}
	if channelPermissions(guild, parent, bot.ID, botMember.Roles)&threadHistoryReadPermissions != threadHistoryReadPermissions {
		return threadHistoryAccess{}, fmt.Errorf("%w: bot %s lacks View Channel or Read Message History in %s", errThreadHistoryDenied, bot.ID, parent.ID)
	}
	member, err := discord.GuildMember(guild.ID, requesterID)
	if err != nil {
		return threadHistoryAccess{}, fmt.Errorf("%w: cannot read requester %s: %w", errThreadHistoryDenied, requesterID, err)
	}
	permissions := channelPermissions(guild, parent, requesterID, member.Roles)
	// Discord v10 limits timed-out members to View Channel and Read Message
	// History, with exemptions for owners and administrators.
	// https://discord.com/developers/docs/topics/permissions#permissions-for-timed-out-members
	if until := member.CommunicationDisabledUntil; until != nil && until.After(time.Now()) && permissions&discordgo.PermissionAdministrator == 0 {
		permissions &= threadHistoryReadPermissions
	}
	access := threadHistoryAccess{
		requesterID: requesterID,
		parentID:    parent.ID,
		canRead:     permissions&threadHistoryReadPermissions == threadHistoryReadPermissions,
	}
	if thread.Type == discordgo.ChannelTypeGuildPrivateThread && permissions&discordgo.PermissionManageThreads == 0 {
		access.checkMembership = func() error {
			if _, err := discord.ThreadMember(thread.ID, requesterID, false); err != nil {
				return fmt.Errorf("%w: requester %s is not a member of private thread %s: %w", errThreadHistoryDenied, requesterID, thread.ID, err)
			}
			return nil
		}
	}
	return access, nil
}

// channelPermissions computes a member's permissions in a channel the way
// Discord documents it (https://discord.com/developers/docs/topics/permissions,
// "Permission Overwrites"). Guild ownership and Administrator from guild roles
// grant the bits needed by the guard before channel overwrites apply. For other
// members, the channel's @everyone overwrite, combined role overwrites and
// member overwrite apply in that order.
func channelPermissions(guild *discordgo.Guild, channel *discordgo.Channel, userID string, roleIDs []string) int64 {
	if userID == guild.OwnerID {
		return privilegedThreadHistoryPermissions
	}
	held := make(map[string]bool, len(roleIDs))
	for _, id := range roleIDs {
		held[id] = true
	}
	var permissions int64
	for _, role := range guild.Roles {
		if role.ID == guild.ID || held[role.ID] {
			permissions |= role.Permissions
		}
	}
	if permissions&discordgo.PermissionAdministrator != 0 {
		return privilegedThreadHistoryPermissions
	}
	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.Type == discordgo.PermissionOverwriteTypeRole && overwrite.ID == guild.ID {
			permissions &^= overwrite.Deny
			permissions |= overwrite.Allow
		}
	}
	var deny, allow int64
	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.Type == discordgo.PermissionOverwriteTypeRole && overwrite.ID != guild.ID && held[overwrite.ID] {
			deny |= overwrite.Deny
			allow |= overwrite.Allow
		}
	}
	permissions &^= deny
	permissions |= allow
	for _, overwrite := range channel.PermissionOverwrites {
		if overwrite.Type == discordgo.PermissionOverwriteTypeMember && overwrite.ID == userID {
			permissions &^= overwrite.Deny
			permissions |= overwrite.Allow
		}
	}
	return permissions
}
