package tui

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/human"
	"github.com/axadrn/moin/internal/ui/terminal"
)

type asking struct {
	title string
	part  terminal.Part
	then  func() tea.Cmd
}

type stepMsg struct {
	line string
	next tea.Cmd
}

type doneMsg struct {
	key  appKey
	done string
	err  error
	said string
}

func (m *model) answer(key tea.KeyPressMsg) tea.Cmd {
	asked := m.asking
	asked.part.Update(key)
	if !asked.part.Done() {
		return nil
	}
	m.asking = nil
	if asked.part.Stopped() {
		m.message = asked.part.Line()
		return nil
	}
	return asked.then()
}

func (m *model) confirm(title, question string, yes func() tea.Cmd) {
	c := &terminal.Confirm{Question: question}
	m.asking = &asking{title: title, part: c, then: func() tea.Cmd {
		if !c.Yes {
			m.message = c.Line()
			return nil
		}
		return yes()
	}}
}

func (m *model) pick(title string, p *terminal.Picker, picked func(index int) tea.Cmd) {
	m.asking = &asking{title: title, part: p, then: func() tea.Cmd { return picked(p.Picked()) }}
}

func (m *model) ready() (appKey, bool) {
	if m.action != nil {
		return appKey{}, false
	}
	return m.current()
}

func (m *model) start(key appKey, verb, what string, work func(log io.Writer) doneMsg) tea.Cmd {
	m.action = &action{key: key, verb: verb, what: what, since: time.Now()}
	m.message = ""
	reader, writer := io.Pipe()
	lines := bufio.NewScanner(reader)
	lines.Buffer(make([]byte, 64*1024), 1024*1024)
	result := make(chan doneMsg, 1)
	go func() {
		msg := work(writer)
		writer.Close()
		result <- msg
	}()
	var next tea.Cmd
	next = func() tea.Msg {
		if lines.Scan() {
			return stepMsg{line: lines.Text(), next: next}
		}
		go io.Copy(io.Discard, reader)
		return <-result
	}
	return next
}

func (m *model) gotStep(msg stepMsg) tea.Cmd {
	if m.action == nil {
		return msg.next
	}
	m.action.said = append(m.action.said, msg.line)
	if text, isStep := terminal.LogLine(msg.line); isStep {
		m.action.step = text
	}
	return msg.next
}

func (m *model) gotDone(msg doneMsg) tea.Cmd {
	said := msg.said
	if m.action != nil {
		said += strings.Join(m.action.said, "\n")
		took := time.Since(m.action.since)
		m.action = nil
		if msg.err == nil {
			msg.done += terminal.Took(took)
		}
	}
	if msg.err != nil {
		m.message = terminal.Failed(m.why(msg.err, said))
		return nil
	}
	m.message = terminal.Done(msg.done)
	if msg.key.server == "" {
		return nil
	}
	m.forget(msg.key)
	return tea.Batch(m.ask(msg.key.server), m.askFacts())
}

func (m *model) askRestart() tea.Cmd {
	key, ok := m.ready()
	if !ok {
		return nil
	}
	m.confirm("Restart "+key.app, fmt.Sprintf("%s on %s stops for a moment and starts again, with its env and domains as they are now. Restart it?", key.app, key.server), func() tea.Cmd { return m.restart(key) })
	return nil
}

func (m *model) restart(key appKey) tea.Cmd {
	restart := m.cli.Restart
	return m.start(key, "restarting", "restarting "+key.app, func(log io.Writer) doneMsg {
		result, err := restart(m.ctx, key.server, key.app, log)
		return doneMsg{key: key, done: fmt.Sprintf("%s runs %s", key.app, releaseName(result.Release)), err: err}
	})
}

func (m *model) askRollback() tea.Cmd {
	key, ok := m.ready()
	if !ok {
		return nil
	}
	known := m.facts[key]
	if known == nil || !known.loaded {
		m.message = terminal.Muted.Render("Asking " + key.server + " for the releases of " + key.app + ". Press b again in a moment.")
		return m.askFacts()
	}
	if known.err != "" {
		m.message = terminal.Failed(known.err)
		return nil
	}
	p := &terminal.Picker{Question: "Go back to which deploy of " + key.app + "?"}
	p.Choices, p.Cursor = m.cli.ReleaseChoices(known.releases, time.Now())
	if p.Cursor < 0 {
		m.message = terminal.Failed(key.app + " has no older deploy to go back to")
		return nil
	}
	releases := known.releases
	m.pick("Roll back "+key.app, p, func(index int) tea.Cmd {
		number := releases[index].Number
		m.confirm("Roll back "+key.app, fmt.Sprintf("Go back to %s of %s? It runs with the env and domains as they are now.", releaseName(number), key.app), func() tea.Cmd { return m.rollback(key, number) })
		return nil
	})
	return nil
}

func (m *model) rollback(key appKey, number int) tea.Cmd {
	rollback := m.cli.Rollback
	return m.start(key, "rolling back", "rolling back "+key.app, func(log io.Writer) doneMsg {
		result, err := rollback(m.ctx, key.server, key.app, number, log)
		return doneMsg{key: key, done: fmt.Sprintf("%s runs %s again, as %s", key.app, releaseName(result.From), releaseName(result.Release)), err: err}
	})
}

func (m *model) askBackup() tea.Cmd {
	key, ok := m.ready()
	if !ok {
		return nil
	}
	m.confirm("Back up "+key.app, fmt.Sprintf("Take a copy of every database of %s now? The app keeps running.", key.app), func() tea.Cmd { return m.backup(key) })
	return nil
}

func (m *model) backup(key appKey) tea.Cmd {
	backup := m.cli.Backup
	return m.start(key, "copying", "copying the databases of "+key.app, func(log io.Writer) doneMsg {
		var said bytes.Buffer
		copied, err := backup(m.ctx, key.server, key.app, &said)
		names := []string{}
		for _, copy := range copied {
			names = append(names, copy.Database)
		}
		return doneMsg{key: key, done: "Copied " + strings.Join(names, " and ") + " of " + key.app, err: err, said: said.String()}
	})
}

func (m *model) askRestore() tea.Cmd {
	key, ok := m.ready()
	if !ok {
		return nil
	}
	known := m.facts[key]
	if known == nil || !known.loaded {
		m.message = terminal.Muted.Render("Asking " + key.server + " for the copies of " + key.app + ". Press enter again in a moment.")
		return m.askFacts()
	}
	type copyOf struct{ database, id, where string }
	var copies []copyOf
	p := &terminal.Picker{Question: "Put the data of " + key.app + " back to which copy?"}
	now := time.Now()
	for _, database := range known.backups {
		for _, copy := range database.Copies {
			copies = append(copies, copyOf{database.Database, copy.ID, copy.Where})
			details := database.Database + "  " + human.Size(float64(copy.Size))
			if copy.Where != "" {
				details += "  " + copy.Where
			}
			p.Choices = append(p.Choices, terminal.Choice{Name: copy.ID, Hint: human.Ago(copy.At, now) + "  " + terminal.Muted.Render(details)})
		}
		for _, undo := range database.Undos {
			copies = append(copies, copyOf{database.Database, "undo-" + undo.ID, ""})
			p.Choices = append(p.Choices, terminal.Choice{Name: "undo-" + undo.ID, Hint: human.Ago(undo.At, now) + "  " + terminal.Muted.Render(database.Database+"  before a restore")})
		}
	}
	if len(copies) == 0 {
		m.message = terminal.Failed(key.app + " has no copy to go back to yet. Take one with c")
		return nil
	}
	m.pick("Restore "+key.app, p, func(index int) tea.Cmd {
		chosen := copies[index]
		if chosen.where != "" && !strings.HasPrefix(chosen.where, "bucket") {
			m.message = terminal.Warn("Restore " + chosen.where + " copies with " + terminal.Accent.Render(fmt.Sprintf("%s backup restore --app %s --server %s --to %s", build.Name, key.app, key.server, chosen.id)))
			return nil
		}
		m.confirm("Restore "+key.app, fmt.Sprintf("Put %s of %s back to %s? The app stops for a moment. You can undo it.", chosen.database, key.app, chosen.id), func() tea.Cmd { return m.restore(key, chosen.database, chosen.id) })
		return nil
	})
	return nil
}

func (m *model) restore(key appKey, database, to string) tea.Cmd {
	restore := m.cli.Restore
	return m.start(key, "restoring", "restoring "+database+" of "+key.app, func(log io.Writer) doneMsg {
		var said bytes.Buffer
		restored, err := restore(m.ctx, key.server, key.app, database, to, &said)
		return doneMsg{key: key, done: fmt.Sprintf("%s of %s is back at %s. Undo: %s", restored.Database, key.app, restored.To, restored.Undo), err: err, said: said.String()}
	})
}

func (m *model) openAddress() tea.Cmd {
	key, ok := m.current()
	if !ok {
		return nil
	}
	app, _ := m.appStatus(key)
	if len(app.Addresses) == 0 {
		m.message = terminal.Failed(fmt.Sprintf("%s has no address yet. Add one with `%s domain add <domain> --app %s --server %s`", key.app, build.Name, key.app, key.server))
		return nil
	}
	address, open := app.Addresses[0], m.open
	return func() tea.Msg {
		if err := open(address); err != nil {
			return doneMsg{done: "Open it in your browser: " + address}
		}
		return doneMsg{done: "Opened " + address}
	}
}

type composeMsg struct {
	app    string
	server string
	file   string
	err    error
}

func (m *model) askCompose() tea.Cmd {
	key, ok := m.current()
	if !ok {
		return nil
	}
	m.message = terminal.Muted.Render("Asking " + key.server + " for the compose file of " + key.app + ".")
	compose, ctx := m.cli.Compose, m.ctx
	return func() tea.Msg {
		var said bytes.Buffer
		file, err := compose(ctx, key.server, key.app, &said)
		if err != nil {
			err = errors.New(m.why(err, said.String()))
		}
		return composeMsg{app: key.app, server: key.server, file: file, err: err}
	}
}

func (m *model) gotCompose(msg composeMsg) tea.Cmd {
	if msg.err != nil {
		m.message = terminal.Failed(msg.err.Error())
		return nil
	}
	m.message = ""
	pager := strings.Fields(os.Getenv("PAGER"))
	if len(pager) == 0 {
		pager = []string{"less"}
	}
	cmd := exec.Command(pager[0], pager[1:]...)
	cmd.Stdin = strings.NewReader(msg.file)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return doneMsg{done: "Save it with " + build.Name + " app compose --app " + msg.app + " --server " + msg.server + " > compose.yml", err: err}
	})
}

func releaseName(number int) string {
	return "v" + strconv.Itoa(number)
}
