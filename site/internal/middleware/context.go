package middleware

import (
	"context"
	"net/http"

	"github.com/axadrn/moin/site/internal/config"
)

type contextKey string

const (
	urlPathKey      contextKey = "url_path"
	renderConfigKey contextKey = "render_config"
	starsKey        contextKey = "stars"
)

func URLPath(ctx context.Context) string {
	path, _ := ctx.Value(urlPathKey).(string)
	return path
}

func WithURLPath(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, urlPathKey, path)
}

func RenderConfig(ctx context.Context) config.RenderConfig {
	cfg, _ := ctx.Value(renderConfigKey).(config.RenderConfig)
	return cfg
}

func WithRenderConfig(ctx context.Context, cfg config.RenderConfig) context.Context {
	return context.WithValue(ctx, renderConfigKey, cfg)
}

func Stars(ctx context.Context) string {
	stars, _ := ctx.Value(starsKey).(string)
	return stars
}

func WithStars(ctx context.Context, stars string) context.Context {
	return context.WithValue(ctx, starsKey, stars)
}

func RenderContext(render config.RenderConfig) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := WithRenderConfig(r.Context(), render)
			ctx = WithURLPath(ctx, r.URL.Path)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
