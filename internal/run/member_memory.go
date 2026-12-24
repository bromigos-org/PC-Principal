package run

import (
	"os"
	"strings"
)

// memberMemoryCommandsEnabledEnv switches on the `memory` and `forget`
// commands. They are off unless it is "true".
const memberMemoryCommandsEnabledEnv = "DISCORD_MEMORY_COMMANDS_ENABLED"

func memberMemoryCommandsEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv(memberMemoryCommandsEnabledEnv)), "true")
}
