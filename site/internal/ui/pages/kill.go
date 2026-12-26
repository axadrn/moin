package pages

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/site/internal/model"
)

type KillSwap struct {
	model.Price
	ID      string
	Name    string
	Href    string
	Command string
}

var killSeats = []string{"1", "5", "10", "25"}

const killTeam = 5

func killConnectCommand() string {
	return build.Name + " cloud connect --server my-server"
}

func killSeatOptions() []components.Option {
	options := make([]components.Option, 0, len(killSeats))
	for _, seats := range killSeats {
		options = append(options, components.Option{Value: seats, Label: seats})
	}
	return options
}

func killCost(s KillSwap) int64 {
	if s.PerSeat {
		return s.Cents() * killTeam
	}
	return s.Cents()
}

func killTotal(swaps []KillSwap) int64 {
	var total int64
	for _, s := range swaps {
		if s.Ticked {
			total += killCost(s)
		}
	}
	return total
}

func killHasPlaceholder(command string) bool {
	return strings.Contains(command, "<") && strings.Contains(command, ">")
}

func killCommands(swaps []KillSwap) []string {
	connect := killConnectCommand()
	needsConnect := false
	var commands []string
	for _, s := range swaps {
		if !s.Ticked {
			continue
		}
		if s.App == "" && s.Command != connect {
			needsConnect = true
		}
		if killHasPlaceholder(s.Command) {
			continue
		}
		if !slices.Contains(commands, s.Command) {
			commands = append(commands, s.Command)
		}
	}
	if !needsConnect {
		return commands
	}
	commands = slices.DeleteFunc(commands, func(c string) bool { return c == connect })
	return append([]string{connect}, commands...)
}

func killCopyAll(swaps []KillSwap) string {
	return strings.Join(killCommands(swaps), " && \\\n")
}

func killEmpty(swaps []KillSwap) string {
	for _, s := range swaps {
		if s.Ticked {
			return ""
		}
	}
	return "Tick a bill to see its command."
}

func killMoreBills(swaps []KillSwap) string {
	more := 0
	for _, s := range swaps {
		if !s.Ticked {
			more++
		}
	}
	if more == 0 {
		return ""
	}
	return human.Counted(more, "more bill", "more bills")
}

func killChecked(swaps []KillSwap) string {
	var oldest time.Time
	for _, s := range swaps {
		day, err := s.CheckedDay()
		if err != nil {
			continue
		}
		if oldest.IsZero() || day.Before(oldest) {
			oldest = day
		}
	}
	if oldest.IsZero() {
		return ""
	}
	return oldest.Format("January 2006")
}

func killMoney(cents int64) string {
	whole := human.Count(cents / 100)
	fraction := strconv.FormatInt(cents%100, 10)
	if len(fraction) == 1 {
		fraction = "0" + fraction
	}
	return "$" + whole + "." + fraction
}

func killYearBack(s KillSwap) string {
	return strings.TrimSuffix(killMoney(killCost(s)*12), ".00") + " a year back"
}
