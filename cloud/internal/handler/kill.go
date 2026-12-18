package handler

import (
	"io/fs"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/axadrn/moin/cloud/internal/model"
	"github.com/axadrn/moin/cloud/internal/service"
	"github.com/axadrn/moin/cloud/internal/ui/pages"
	"github.com/axadrn/moin/internal/build"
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
		swap := pages.KillSwap{Price: price, ID: strings.Trim(notID.ReplaceAllString(strings.ToLower(price.Tool), "-"), "-")}
		if price.App == "" {
			swap.Name = build.Name + " cloud"
			swap.Command = build.Name + " cloud connect --server my-server"
		} else {
			at := slices.IndexFunc(entries, func(e model.CatalogEntry) bool { return e.Slug == price.App })
			if at < 0 {
				slog.Error("prices: no such catalog app", "tool", price.Tool, "app", price.App)
				continue
			}
			swap.Name = entries[at].Name
			swap.Href = "/catalog/" + price.App
			swap.Command = build.Name + " app deploy --app " + price.App + " --server my-server --catalog " + price.App
		}
		swaps = append(swaps, swap)
	}
	return swaps
}
