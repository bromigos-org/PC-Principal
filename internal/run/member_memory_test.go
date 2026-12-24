package run

import "testing"

func TestMemberMemoryCommands_are_off_unless_the_switch_is_true(t *testing.T) {
	cases := map[string]bool{"": false, "false": false, "1": false, "yes": false, "true": true, "TRUE": true, " true ": true}
	for value, want := range cases {
		t.Setenv(memberMemoryCommandsEnabledEnv, value)
		if got := memberMemoryCommandsEnabled(); got != want {
			t.Errorf("%s=%q: expected %t, got %t", memberMemoryCommandsEnabledEnv, value, want, got)
		}
	}
}
