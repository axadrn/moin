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
)

func URLPath(ctx context.Context) string {
	path, _ := ctx.Value(urlPathKey).(string)
	return path
}

func withURLPath(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, urlPathKey, path)
}

func RenderConfig(ctx context.Context) config.RenderConfig {
	cfg, _ := ctx.Value(renderConfigKey).(config.RenderConfig)
	return cfg
}

func withRenderConfig(ctx context.Context, cfg config.RenderConfig) context.Context {
	return context.WithValue(ctx, renderConfigKey, cfg)
}

func SignedIn(ctx context.Context) bool {
	in, _ := ctx.Value(signedInKey).(bool)
	return in
}

func withSignedIn(ctx context.Context, in bool) context.Context {
	return context.WithValue(ctx, signedInKey, in)
}

func RenderContext(render config.RenderConfig, signedIn func(*http.Request) bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := withRenderConfig(r.Context(), render)
			ctx = withURLPath(ctx, r.URL.Path)
			w.Header().Add("Vary", "Cookie")
			ctx = withSignedIn(ctx, signedIn(r))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
