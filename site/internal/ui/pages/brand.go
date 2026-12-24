package pages

import (
	"strconv"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/internal/ui/components"
	"github.com/axadrn/moin/site/internal/ui/marketing"
)

const brandMarkPath = "M0 12a12 12 0 1 0 24 0a12 12 0 1 0 -24 0ZM4 12A8 8 0 0 1 20 12Z"

func brandFiles(drawing, color string) []marketing.Download {
	var files []marketing.Download
	for _, ext := range []string{"svg", "png"} {
		name := drawing + "-" + color + "." + ext
		files = append(files, marketing.Download{
			Label: map[string]string{"svg": "SVG", "png": "PNG"}[ext],
			Href:  components.AssetURL("/assets/brand/" + name),
			Name:  build.Name + "-" + name,
		})
	}
	return files
}

var brandDrawings = []struct{ Name, File string }{
	{"Mark", "mark"},
	{"Wordmark", "wordmark"},
	{"Lockup", "lockup"},
}

var brandNeutrals = []marketing.SwatchProps{
	{Name: "Ink", Token: "primary", Light: "#1c1b18", Dark: "#eae7df"},
	{Name: "Text", Token: "foreground", Light: "#1c1b18", Dark: "#eae7df"},
	{Name: "Quiet text", Token: "muted-foreground", Light: "#6b685f", Dark: "#9a968b"},
	{Name: "Ground", Token: "background", Light: "#f6f4ef", Dark: "#141413"},
	{Name: "Card", Token: "card", Light: "#fbfaf6", Dark: "#1c1b19"},
	{Name: "Control", Token: "muted", Light: "#ece9e1", Dark: "#262522"},
	{Name: "Terminal", Token: "terminal", Light: "#efece5", Dark: "#1b1a18"},
	{Name: "Terminal text", Token: "terminal-foreground", Light: "#1c1b18", Dark: "#eae7df"},
}

var brandStates = []marketing.SwatchProps{
	{Name: "Live", Token: "live", Light: "#2f7d4c", Dark: "#63b57f"},
	{Name: "Running", Token: "running", Light: "#a66d1f", Dark: "#d9a441"},
	{Name: "Failed", Token: "failed", Light: "#b83b32", Dark: "#e06c62"},
	{Name: "Idle", Token: "idle", Light: "#8a867c", Dark: "#7a766c"},
}

func brandCompare() components.CompareProps {
	p := homeCompare()
	p.Columns = p.Columns[:min(3, len(p.Columns))]
	return p
}

var brandSpace = []struct {
	Name string
	Px   int64
}{
	{"--space-8", 32},
	{"--space-6", 24},
	{"--space-5", 20},
	{"--space-4", 16},
	{"--space-3", 12},
	{"--space-2", 8},
	{"--space-1", 4},
}

func brandSpaceBars() components.BarsProps {
	var p components.BarsProps
	for _, step := range brandSpace {
		p.Rows = append(p.Rows, components.BarRow{Label: step.Name, Value: strconv.FormatInt(step.Px, 10) + " px", Share: step.Px * 100 / brandSpace[0].Px})
	}
	return p
}

var brandVoice = []struct {
	Rule, Do, Dont string
}{
	{"Short sentences. No commas in titles.", "Deploy anything. Lose nothing.", "Deploy anything, and never lose a thing again!"},
	{"One idea per line.", "Your server updates when you say so.", "Updates are manual, signed and safe, so nothing breaks."},
	{"Plain words.", build.Name + " restores a backup every day.", "Leverage automated restore verification workflows."},
	{"“I” only in the story.", "I built " + build.Name + " and named it after home.", "The team is excited to announce our journey."},
	{"“We” only for the company.", "We can't read your backups.", "We deploy your app to your server."},
}
