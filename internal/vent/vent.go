// Package vent knows which Discord channels hold the anonymous vent forum's
// posts, and which of those posts the bot has already made anonymous.
//
// Everything here is read from Discord itself: the forum by its name, a post
// by its parent, and an anonymous post by its owner, which is the bot for
// every thread the bot posted again. Nothing is kept in memory or in a store,
// so a restart forgets nothing.
package vent

import (
	"github.com/bwmarrin/discordgo"
)

// ForumName is the name of the forum whose posts the bot reposts anonymously.
const ForumName = "vent-anonymously"

// Lookup finds a channel or thread by its ID.
type Lookup func(channelID string) (*discordgo.Channel, error)

// Where says whether a channel holds vent posts.
type Where int

const (
	// Elsewhere is any channel outside the vent forum.
	Elsewhere Where = iota
	// Forum is the vent forum itself.
	Forum
	// Post is a thread in the vent forum: one post and its replies.
	Post
	// Unknown means the channel, or the channel it sits under, could not be
	// looked up. It may be in the vent forum, so callers treat it as private.
	Unknown
)

// Private reports whether nothing from this channel may be recorded: the vent
// forum, its posts, and any channel that cannot be placed.
func (w Where) Private() bool {
	return w != Elsewhere
}

// IsForum reports whether channel is the vent forum itself.
func IsForum(channel *discordgo.Channel) bool {
	return channel != nil && !channel.IsThread() && channel.Name == ForumName
}

// Locate places the channel with the given ID. It returns the channel when it
// could be looked up.
func Locate(lookup Lookup, channelID string) (Where, *discordgo.Channel) {
	channel, err := lookup(channelID)
	if err != nil || channel == nil {
		return Unknown, nil
	}
	return LocateChannel(lookup, channel), channel
}

// LocateChannel places a channel the caller already has, looking up only the
// channel it sits under.
func LocateChannel(lookup Lookup, channel *discordgo.Channel) Where {
	if channel == nil {
		return Unknown
	}
	if IsForum(channel) {
		return Forum
	}
	if !channel.IsThread() {
		return Elsewhere
	}
	if channel.ParentID == "" {
		return Unknown
	}
	parent, err := lookup(channel.ParentID)
	if err != nil || parent == nil {
		return Unknown
	}
	if IsForum(parent) {
		return Post
	}
	return Elsewhere
}

// Ownership says who started a post in the vent forum.
type Ownership int

const (
	// ByBot is a post the bot made anonymous. Replies in it are posted again
	// as "Anonymous".
	ByBot Ownership = iota
	// ByMember is a post a member made, not yet posted again by the bot.
	ByMember
	// OwnerUnknown is a post whose owner Discord did not say.
	OwnerUnknown
)

// Owner says who started the post (thread) in the vent forum.
func Owner(post *discordgo.Channel, botID string) Ownership {
	switch {
	case post == nil || post.OwnerID == "" || botID == "":
		return OwnerUnknown
	case post.OwnerID == botID:
		return ByBot
	default:
		return ByMember
	}
}

// FromMap is a Lookup over channels already listed, such as a guild's
// channels and active threads.
func FromMap(channels map[string]*discordgo.Channel) Lookup {
	return func(channelID string) (*discordgo.Channel, error) {
		if channel, ok := channels[channelID]; ok && channel != nil {
			return channel, nil
		}
		return nil, discordgo.ErrStateNotFound
	}
}

// FromSession looks a channel up in the session's state first and asks
// Discord only when the state does not have it.
func FromSession(s *discordgo.Session) Lookup {
	return func(channelID string) (*discordgo.Channel, error) {
		if s == nil || channelID == "" {
			return nil, discordgo.ErrStateNotFound
		}
		if s.State != nil {
			if channel, err := s.State.Channel(channelID); err == nil {
				return channel, nil
			}
		}
		return s.Channel(channelID)
	}
}

// IsPost reports whether a thread is, or may be, a post in the vent forum: a
// thread whose parent is the forum, or one whose parent cannot be looked up.
// The forum itself is not a post: its name and topic are set by the server's
// admins, not by members.
func IsPost(lookup Lookup, channel *discordgo.Channel) bool {
	where := LocateChannel(lookup, channel)
	return where == Post || where == Unknown
}

// WithoutPosts drops the vent forum's posts, and any thread that cannot be
// placed, from a list of channels and threads. lookup should know every
// channel of the guild.
func WithoutPosts(lookup Lookup, channels []*discordgo.Channel) []*discordgo.Channel {
	result := make([]*discordgo.Channel, 0, len(channels))
	for _, channel := range channels {
		if !IsPost(lookup, channel) {
			result = append(result, channel)
		}
	}
	return result
}
