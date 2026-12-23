package runner

import "testing"

func TestValidateArgsRejectsSingleDashAndDaemonSubcommands(t *testing.T) {
	commands := []Command{
		{Words: []string{"app", "rm"}, Flags: []Flag{{Name: "yes"}}},
		{Words: []string{"daemon", "unlock"}},
	}
	if _, err := ValidateArgs(commands, []string{"app", "rm", "-yes"}); err == nil {
		t.Fatal("expected single-dash flag -yes to be rejected")
	}
	if _, err := ValidateArgs(commands, []string{"daemon", "unlock"}); err == nil {
		t.Fatal("expected daemon unlock to be rejected")
	}
	if _, err := ValidateArgs(commands, []string{"app", "rm", "--yes"}); err != nil {
		t.Fatalf("unexpected error for valid --yes flag: %v", err)
	}
}
