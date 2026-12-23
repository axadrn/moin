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
	p := &terminal.Picker{Question: "Run which command?"}
	for _, command := range m.cli.Commands {
		p.Choices = append(p.Choices, terminal.Choice{Name: command.Name(), Hint: terminal.Muted.Render(command.Does)})
	}
	m.ask("Commands", p, func() tea.Cmd {
		if p.Stopped() {
			return nil
		}
		return m.prepare(m.cli.Commands[p.Picked()], nil, true)
	})
	return nil
}

func (m *model) runLine(line string) tea.Cmd {
	words := strings.Fields(line)
	command, ok := runner.Match(m.cli.Commands, words)
	if !ok {
		m.message = terminal.Failed(build.Name + " has no command " + line)
		return nil
	}
	return m.prepare(command, words[len(command.Words):], false)
}

func (m *model) prepare(command runner.Command, preset []string, palette bool) tea.Cmd {
	if m.busy(command) {
		return nil
	}
	m.message = ""
	j := &job{command: command, flags: map[string]string{}, review: command.Review}
	if palette {
		j.review = j.review || slices.ContainsFunc(command.Flags, func(flag runner.Flag) bool { return flag.Name != "app" && flag.Name != "server" })
	}
	key, _ := m.selection()
	for _, flag := range command.Flags {
		switch {
		case flag.Name == "server" && key.server != "":
			j.flags["server"] = key.server
		case flag.Name == "app" && key.app != "":
			j.flags["app"] = key.app
		}
	}
	for _, flag := range preset {
		j.flags[strings.TrimPrefix(flag, "--")] = "true"
	}
	return m.askWord(j, 0)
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
	m.ask(j.command.Name(), i, func() tea.Cmd {
		if i.Stopped() {
			m.message = i.Line()
			return nil
		}
		answer := strings.TrimSpace(i.Value)
		switch {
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
	p := &terminal.Picker{Question: runner.ShellLine(j.args()), Cursor: cursor, Choices: []terminal.Choice{{Name: "Run", Always: true}}}
	for _, flag := range j.command.Flags {
		p.Choices = append(p.Choices, terminal.Choice{Name: j.shown(flag), Hint: terminal.Muted.Render(flag.Does)})
	}
	m.ask(j.command.Name(), p, func() tea.Cmd {
		if p.Stopped() {
			m.message = p.Line()
			return nil
		}
		if p.Picked() == 0 {
			return m.launch(j)
		}
		return m.change(j, p.Picked())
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
	m.ask(j.command.Name(), i, func() tea.Cmd {
		value := strings.TrimSpace(i.Value)
		switch {
		case i.Stopped():
		case value == "-":
			m.message = terminal.Failed("- is for a pipe. In the terminal UI, name a file")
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
	for _, flag := range j.command.Flags {
		value, set := j.flags[flag.Name]
		switch {
		case !set:
		case flag.Value == "":
			args = append(args, "--"+flag.Name)
		default:
			args = append(args, "--"+flag.Name, value)
		}
	}
	if split {
		args = append(append(args, "--"), j.words...)
	}
	return args
}
