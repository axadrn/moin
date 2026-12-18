package middleware

import (
	"context"
	"net/http"

	"github.com/axadrn/moin/cloud/internal/config"
)

type contextKey string

const (
	urlPathKey      contextKey = "url_path"
	renderConfigKey contextKey = "render_config"
	signedInKey     contextKey = "signed_in"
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

func SignedIn(ctx context.Context) bool {
	in, _ := ctx.Value(signedInKey).(bool)
	return in
}

func WithSignedIn(ctx context.Context, in bool) context.Context {
	return context.WithValue(ctx, signedInKey, in)
}

func Stars(ctx context.Context) string {
	stars, _ := ctx.Value(starsKey).(string)
	return stars
}

func WithStars(ctx context.Context, stars string) context.Context {
	return context.WithValue(ctx, starsKey, stars)
}

func RenderContext(render config.RenderConfig, signedIn func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := WithRenderConfig(r.Context(), render)
			ctx = WithURLPath(ctx, r.URL.Path)
			w.Header().Add("Vary", "Cookie")
			ctx = WithSignedIn(ctx, signedIn(r))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
