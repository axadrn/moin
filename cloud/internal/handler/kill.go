package handler

import (
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/axadrn/moin/cloud/content"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
	"github.com/axadrn/moin/internal/build"
)

func Kill(files fs.FS, entries []content.CatalogApp) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		prices, err := content.Prices(files)
		if err != nil {
			renderError(w, "prices", err)
			return
		}
		render(w, r, pages.Kill(KillSwaps(prices, entries), len(entries)))
	}
}

var notID = regexp.MustCompile(`[^a-z0-9]+`)

func KillSwaps(prices []content.Price, entries []content.CatalogApp) []pages.KillSwap {
	swaps := make([]pages.KillSwap, 0, len(prices))
	for _, price := range prices {
		swap := pages.KillSwap{Price: price, ID: strings.Trim(notID.ReplaceAllString(strings.ToLower(price.Tool), "-"), "-")}
		if price.App == "" {
			swap.Name = build.Name + " cloud"
			swap.Command = build.Name + " watcher connect --server my-server"
		} else {
			at := slices.IndexFunc(entries, func(e content.CatalogApp) bool { return e.Slug == price.App })
			if at < 0 {
				slog.Error("prices: no such catalog app", "tool", price.Tool, "app", price.App)
				continue
			}
			swap.Name = entries[at].Name
			swap.Href = "/catalog/" + price.App
			swap.Command = build.Name + " deploy --app " + price.App + " --server my-server --catalog " + price.App
		}
		swaps = append(swaps, swap)
	}
	return swaps
}
