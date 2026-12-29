package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/runner"
	"github.com/axadrn/moin/internal/ui/terminal"
)

type job struct {
	command runner.Command
	words   []string
	flags   map[string]string
	review  bool
}

func (m *model) openPalette() tea.Cmd {
	p := &terminal.Picker{Question: "Run a command"}
	var available []runner.Command
	for _, command := range m.cli.Commands {
		if _, err := runner.ValidateArgs(m.cli.Commands, command.Words); err != nil {
			continue
		}
		available = append(available, command)
		p.Choices = append(p.Choices, terminal.Choice{Name: command.Name(), Hint: terminal.Muted.Render(command.Does)})
	}
	m.ask("Commands", p, func() tea.Cmd {
		if p.Stopped() || p.Picked() < 0 || p.Picked() >= len(available) {
			return nil
		}
		return m.prepare(available[p.Picked()], nil, true)
	})
	return nil
}

func (m *model) runAction(line string, review bool) tea.Cmd {
	words := strings.Fields(line)
	command, ok := runner.Match(m.cli.Commands, words)
	if !ok {
		m.message = terminal.Failed(build.Name + " has no command " + line)
		return nil
	}
	return m.prepare(command, words[len(command.Words):], review)
}

func (m *model) buildJob(command runner.Command, preset []string, review bool) (*job, bool) {
	if m.busy(command) {
		return nil, false
	}
	m.message = ""
	j := &job{command: command, flags: map[string]string{}, review: review}
	key, _ := m.selection()
	for _, flag := range command.Flags {
		switch {
		case runner.ReadsFolder(command.Words):
		case flag.Name == "server" && key.server != "":
			j.flags["server"] = key.server
		case flag.Name == "app" && key.app != "":
			j.flags["app"] = key.app
		}
	}
	for i := 0; i < len(preset); i++ {
		if !strings.HasPrefix(preset[i], "--") {
			j.words = append(j.words, preset[i])
			continue
		}
		name := strings.TrimPrefix(preset[i], "--")
		if i+1 < len(preset) && !strings.HasPrefix(preset[i+1], "--") {
			j.flags[name] = preset[i+1]
			i++
		} else {
			j.flags[name] = "true"
		}
	}
	return j, true
}

func (m *model) confirmDirect(words []string, target string) tea.Cmd {
	command, ok := runner.Match(m.cli.Commands, words)
	if !ok {
		m.message = terminal.Failed(build.Name + " has no command " + strings.Join(words, " "))
		return nil
	}
	j, ok := m.buildJob(command, words[len(command.Words):], false)
	if !ok {
		return nil
	}
	return m.confirmRun(j, target)
}

func (m *model) prepare(command runner.Command, preset []string, palette bool) tea.Cmd {
	j, ok := m.buildJob(command, preset, command.Review || palette)
	if !ok {
		return nil
	}
	start := min(len(j.words), len(j.command.Asks))
	if runner.AllowsDashFlag(j.command.Words, "file") && j.flags["file"] != "" {
		start = len(j.command.Asks)
	}
	return m.askWord(j, start)
}

func (m *model) askWord(j *job, index int) tea.Cmd {
	if index == len(j.command.Asks) && j.review {
		return m.review(j, 0)
	}
	if index == len(j.command.Asks) {
		return m.launch(j)
	}
	ask := j.command.Asks[index]
	i := &terminal.Input{Question: ask.Question, Value: ask.Value}
	m.askPreview(j.command.Name(), runner.ShellLine(j.args()), "", i, func() tea.Cmd {
		if i.Stopped() {
			m.message = i.Line()
			return nil
		}
		answer := strings.TrimSpace(i.Value)
		switch {
		case runner.AllowsDashFlag(j.command.Words, "file") && j.flags["file"] == "" && strings.Contains(answer, "="):
			i.Value = ""
			m.message = terminal.Failed("Enter only the variable name here, or use Bulk .env to paste KEY=value lines.")
			return nil
		case ask.Split:
			words, err := runner.ShellWords(answer)
			if err != nil {
				m.message = terminal.Failed(err.Error())
				return nil
			}
			j.words = append(j.words, words...)
		case answer != "":
			j.words = append(j.words, answer)
		}
		return m.askWord(j, index+1)
	})
	return nil
}

func (m *model) review(j *job, cursor int) tea.Cmd {
	preview := runner.ShellLine(j.args())
	p := &terminal.Picker{Question: "Review options", Cursor: cursor, Choices: []terminal.Choice{{Name: "Run", Always: true}}}
	for _, flag := range j.command.Flags {
		p.Choices = append(p.Choices, terminal.Choice{Name: j.shown(flag), Hint: terminal.Muted.Render(flag.Does)})
	}
	m.askPreview(j.command.Name(), preview, "", p, func() tea.Cmd {
		if p.Stopped() {
			m.message = p.Line()
			return nil
		}
		if p.Picked() == 0 {
			switch j.command.Confirm {
			case "type":
				return m.confirmRun(j, confirmTarget(j))
			case "simple":
				return m.confirmRun(j, "")
			}
			return m.launch(j)
		}
		return m.change(j, p.Picked())
	})
	return nil
}

func confirmTarget(j *job) string {
	switch strings.Join(j.command.Words, " ") {
	case "app rollback":
		return j.flags["to"]
	case "app rm", "backup restore":
		return j.flags["app"]
	case "cloud disconnect", "server rm":
		return j.flags["server"]
	default:
		return ""
	}
}

func (m *model) confirmRun(j *job, target string) tea.Cmd {
	preview := runner.ShellLine(j.args())
	addYes := func() {
		if j.command.HasYes && target != "" {
			j.flags["yes"] = "true"
		}
	}
	if j.command.Confirm != "type" || target == "" {
		sure := &terminal.Confirm{Question: "Run " + j.command.Name() + "?"}
		m.askPreview("Confirm "+j.command.Name(), preview, "", sure, func() tea.Cmd {
			if !sure.Yes {
				m.message = sure.Line()
				return nil
			}
			addYes()
			return m.launch(j)
		})
		return nil
	}
	i := &terminal.Input{Question: "Type " + target + " to confirm"}
	m.askPreview("Confirm "+j.command.Name(), preview, target, i, func() tea.Cmd {
		if i.Stopped() {
			m.message = i.Line()
			return nil
		}
		if i.Value != target {
			m.message = terminal.Failed("Confirmation did not match " + target)
			return nil
		}
		addYes()
		return m.launch(j)
	})
	return nil
}

func (m *model) change(j *job, index int) tea.Cmd {
	flag := j.command.Flags[index-1]
	if flag.Value == "" {
		if j.flags[flag.Name] == "" {
			j.flags[flag.Name] = "true"
		} else {
			delete(j.flags, flag.Name)
		}
		return m.review(j, index)
	}
	i := &terminal.Input{Question: "--" + flag.Name + " " + flag.Value, Value: j.flags[flag.Name]}
	m.askPreview(j.command.Name(), runner.ShellLine(j.args()), "", i, func() tea.Cmd {
		value := strings.TrimSpace(i.Value)
		switch {
		case i.Stopped():
		case value == "-" && !runner.AllowsDashFlag(j.command.Words, flag.Name):
			m.message = terminal.Failed("Enter a file path instead of - here.")
		case value != "":
			j.flags[flag.Name] = value
		default:
			delete(j.flags, flag.Name)
		}
		return m.review(j, index)
	})
	return nil
}

func (j *job) shown(flag runner.Flag) string {
	value, set := j.flags[flag.Name]
	switch {
	case set && flag.Value == "":
		return terminal.SymbolDone + " --" + flag.Name
	case set:
		return terminal.SymbolDone + " --" + flag.Name + " " + value
	}
	return "  --" + strings.TrimSpace(flag.Name+" "+flag.Value)
}

func (j *job) args() []string {
	args := slices.Clone(j.command.Words)
	split := slices.ContainsFunc(j.command.Asks, func(ask runner.Ask) bool { return ask.Split }) || slices.ContainsFunc(j.words, func(word string) bool { return strings.HasPrefix(word, "-") })
	if !split {
		args = append(args, j.words...)
	}
	seen := map[string]bool{}
	for _, flag := range j.command.Flags {
		seen[flag.Name] = true
		value, set := j.flags[flag.Name]
		switch {
		case !set:
		case flag.Value == "":
			args = append(args, "--"+flag.Name)
		default:
			args = append(args, "--"+flag.Name, value)
		}
	}
	var extra []string
	for name := range j.flags {
		if !seen[name] {
			extra = append(extra, name)
		}
	}
	slices.Sort(extra)
	for _, name := range extra {
		value := j.flags[name]
		if value == "true" || value == "" {
			args = append(args, "--"+name)
		} else {
			args = append(args, "--"+name, value)
		}
	}
	if split {
		args = append(append(args, "--"), j.words...)
	}
	return args
}
