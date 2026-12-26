package daemon

import (
	"log/slog"
	"log/syslog"

	"github.com/axadrn/moin/internal/build"
)

func LogToJournal() {
	journal, err := syslog.New(syslog.LOG_INFO|syslog.LOG_DAEMON, build.Name)
	if err != nil {
		slog.SetDefault(slog.New(slog.DiscardHandler))
		return
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(journal, nil)))
}
