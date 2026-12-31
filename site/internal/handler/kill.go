package handler

import (
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/axadrn/moin/internal/build"
	"github.com/axadrn/moin/site/internal/model"
	"github.com/axadrn/moin/site/internal/service"
	"github.com/axadrn/moin/site/internal/ui/pages"
)

func Kill(files fs.FS, entries []model.CatalogEntry) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		prices, err := service.Prices(files)
		if err != nil {
			renderError(w, "prices", err)
			return
		}
		render(w, r, pages.Kill(KillSwaps(prices, entries), len(entries)))
	}
}

var notID = regexp.MustCompile(`[^a-z0-9]+`)

func KillSwaps(prices []model.Price, entries []model.CatalogEntry) []pages.KillSwap {
	swaps := make([]pages.KillSwap, 0, len(prices))
	for _, price := range prices {
		swap, ok := buildKillSwap(price, entries)
		if !ok {
			continue
		}
		swaps = append(swaps, swap)
	}
	return swaps
}

func buildKillSwap(price model.Price, entries []model.CatalogEntry) (pages.KillSwap, bool) {
	swap := pages.KillSwap{
		Price: price,
		ID:    strings.Trim(notID.ReplaceAllString(strings.ToLower(price.Tool), "-"), "-"),
	}
	if price.App == "" {
		swap.Name = build.Name + " cloud"
		swap.Command = killCloudCommand(price.Command)
		return swap, true
	}
	at := slices.IndexFunc(entries, func(e model.CatalogEntry) bool { return e.Slug == price.App })
	if at < 0 {
		slog.Error("prices: no such catalog app", "tool", price.Tool, "app", price.App)
		return pages.KillSwap{}, false
	}
	swap.Name = entries[at].Name
	swap.Href = "/catalog/" + price.App
	swap.Command = "mkdir -p " + price.App + " && cd " + price.App + " && " + build.Name + " init --catalog " + price.App
	return swap, true
}

func killCloudCommand(command string) string {
	if _, rest, ok := strings.Cut(strings.TrimSpace(command), " "); ok && rest != "" {
		return build.Name + " " + rest
	}
	return build.Name + " cloud connect --server my-server"
}
