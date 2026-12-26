package report

import (
	"context"
	"strings"
	"testing"
)

func TestSendWantsHTTPS(t *testing.T) {
	err := Send(context.Background(), "http://cloud.example.com", "secret", Report{Server: "prod"})
	if err == nil || !strings.Contains(err.Error(), "https://") {
		t.Errorf("err = %v, want https asked for", err)
	}
	err = Send(context.Background(), "https:///missing-host", "secret", Report{Server: "prod"})
	if err == nil || !strings.Contains(err.Error(), "not a valid URL") {
		t.Errorf("err = %v, want invalid URL error", err)
	}
}
