package commands

import "github.com/bwmarrin/discordgo"

type Command struct {
	Name        string
	Usage       string
	Description string
	Handler     func(*discordgo.Session, *discordgo.MessageCreate)
	// enabled, when set, says whether the command is switched on at the
	// moment. A command that is off is neither listed nor run: a mention of
	// its name is a conversation like any other.
	enabled func() bool
}

var registry []Command

func register(name, usage, description string, handler func(*discordgo.Session, *discordgo.MessageCreate)) {
	registerSwitched(name, usage, description, handler, nil)
}

// registerSwitched registers a command that is on only while enabled says so.
func registerSwitched(name, usage, description string, handler func(*discordgo.Session, *discordgo.MessageCreate), enabled func() bool) {
	registry = append(registry, Command{
		Name:        name,
		Usage:       usage,
		Description: description,
		Handler:     handler,
		enabled:     enabled,
	})
}

// commandsOn are the registered commands that are switched on, in order.
func commandsOn() []Command {
	on := make([]Command, 0, len(registry))
	for _, cmd := range registry {
		if cmd.enabled == nil || cmd.enabled() {
			on = append(on, cmd)
		}
	}
	return on
}
