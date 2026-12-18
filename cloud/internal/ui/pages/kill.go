package pages

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/internal/ui/components"
)

type KillSwap struct {
	service.Price
	ID      string
	Name    string
	Href    string
	Command string
}

var killSeats = []string{"1", "5", "10", "25"}

const killTeam = 5

func killSeatOptions() []components.Option {
	options := make([]components.Option, 0, len(killSeats))
	for _, seats := range killSeats {
		options = append(options, components.Option{Value: seats, Label: seats})
	}
	return options
}

const killCloud = 700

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

func killCommands(swaps []KillSwap) []string {
	var commands []string
	for _, s := range swaps {
		if s.Ticked && !slices.Contains(commands, s.Command) {
			commands = append(commands, s.Command)
		}
	}
	return commands
}

func killCount(swaps []KillSwap) string {
	bills := 0
	for _, s := range swaps {
		if s.Ticked {
			bills++
		}
	}
	commands := len(killCommands(swaps))
	if bills == 0 {
		return "Tick a bill to see its command."
	}
	return killPlural(bills, "bill") + ". " + killPlural(commands, "command") + "."
}

func killPlural(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return strconv.Itoa(n) + " " + word
}

func killChecked(swaps []KillSwap) string {
	var newest time.Time
	for _, s := range swaps {
		if day, err := s.CheckedDay(); err == nil && day.After(newest) {
			newest = day
		}
	}
	return newest.Format("January 2006")
}

func killMoney(cents int64) string {
	whole := strconv.FormatInt(cents/100, 10)
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	fraction := strconv.FormatInt(cents%100, 10)
	if len(fraction) == 1 {
		fraction = "0" + fraction
	}
	return "$" + whole + "." + fraction
}

func killYearBack(s KillSwap) string {
	return strings.TrimSuffix(killMoney(killCost(s)*12), ".00") + " a year back."
}
