package cli

import (
	"bytes"
	"reflect"
	"testing"
)

func TestExecArgs(t *testing.T) {
	own, command := execArgs([]string{"shop", "--service", "db", "--", "psql", "-c", "select 1; drop table x", "--", "-v"})
	if !reflect.DeepEqual(own, []string{"shop", "--service", "db"}) {
		t.Errorf("own = %q", own)
	}
	if !reflect.DeepEqual(command, []string{"psql", "-c", "select 1; drop table x", "--", "-v"}) {
		t.Errorf("command = %q", command)
	}
	if _, command := execArgs([]string{"shop", "ls"}); command != nil {
		t.Errorf("without -- the command is %q", command)
	}
}

func TestRawKeepsBytes(t *testing.T) {
	data := []byte("PGDMP\x1b[31m\x00\xff\x1b]8;;x\x07\x9b2J")
	var colored, plain bytes.Buffer
	colors(&colored).Write(data)
	if bytes.Equal(colored.Bytes(), data) {
		t.Fatal("the writer for colors left the bytes as they are; the test shows nothing")
	}
	raw(colors(&plain)).Write(data)
	if !bytes.Equal(plain.Bytes(), data) {
		t.Errorf("raw wrote %q, want %q", plain.Bytes(), data)
	}
}
