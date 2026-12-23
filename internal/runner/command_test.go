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

func TestValidateArgsAppSQLWriteRequiresConfirm(t *testing.T) {
	commands := []Command{
		{
			Words: []string{"app", "sql"},
			Reads: true,
			Flags: []Flag{
				{Name: "app", Value: "<app>"},
				{Name: "server", Value: "<server>"},
				{Name: "write"},
			},
		},
	}
	readCmd, err := ValidateArgs(commands, []string{"app", "sql", "SELECT 1", "--app", "shop", "--server", "prod"})
	if err != nil {
		t.Fatalf("unexpected error for read sql: %v", err)
	}
	if !readCmd.Reads || readCmd.Confirm != "" {
		t.Fatalf("read sql = (Reads: %v, Confirm: %q), want (true, \"\")", readCmd.Reads, readCmd.Confirm)
	}
	writeCmd, err := ValidateArgs(commands, []string{"app", "sql", "DELETE FROM x", "--app", "shop", "--server", "prod", "--write"})
	if err != nil {
		t.Fatalf("unexpected error for write sql: %v", err)
	}
	if writeCmd.Reads || writeCmd.Confirm != "type" {
		t.Fatalf("write sql = (Reads: %v, Confirm: %q), want (false, \"type\")", writeCmd.Reads, writeCmd.Confirm)
	}
}
