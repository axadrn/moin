package pages

import (
	"strconv"

	"github.com/axadrn/moin/cloud/internal/brand"
	"github.com/axadrn/moin/cloud/internal/ui/marketing"
	"github.com/axadrn/moin/internal/ui/components"
)

const brandMarkPath = "M0 12a12 12 0 1 0 24 0a12 12 0 1 0 -24 0ZM4 12A8 8 0 0 1 20 12Z"

func brandFiles(drawing, color string) []marketing.Download {
	var files []marketing.Download
	for _, ext := range []string{"svg", "png"} {
		name := drawing + "-" + color + "." + ext
		files = append(files, marketing.Download{
			Label: map[string]string{"svg": "SVG", "png": "PNG"}[ext],
			Href:  components.AssetURL("/assets/brand/" + name),
			Name:  brand.Name + "-" + name,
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
	{Name: "Ink", Token: "primary", Light: "#0d0d0d", Dark: "#f2f2f2"},
	{Name: "Text", Token: "foreground", Light: "#000000", Dark: "#ffffff"},
	{Name: "Quiet text", Token: "muted-foreground", Light: "#636366", Dark: "#98989f"},
	{Name: "Ground", Token: "background", Light: "#f2f2f7", Dark: "#000000"},
	{Name: "Card", Token: "card", Light: "#ffffff", Dark: "#1c1c1e"},
	{Name: "Control", Token: "muted", Light: "#e5e5ea", Dark: "#2c2c2e"},
	{Name: "Terminal", Token: "terminal", Light: "#0d0d0d", Dark: "#2c2c2e"},
	{Name: "Terminal text", Token: "terminal-foreground", Light: "#dedede", Dark: "#d7d7d7"},
}

var brandStates = []marketing.SwatchProps{
	{Name: "Live", Token: "live", Light: "#24ae56", Dark: "#47c86e"},
	{Name: "Running", Token: "running", Light: "#c57800", Dark: "#f7b83d"},
	{Name: "Failed", Token: "failed", Light: "#e62b34", Dark: "#fc5855"},
	{Name: "Idle", Token: "idle", Light: "#808080", Dark: "#717171"},
}

func brandCompare() marketing.CompareProps {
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
	{"Plain words.", brand.Name + " restores a backup every day.", "Leverage automated restore verification workflows."},
	{"“I” only in the story.", "I built " + brand.Name + " and named it after home.", "The team is excited to announce our journey."},
	{"“We” only for the company.", "We can't read your backups.", "We deploy your app to your server."},
}
