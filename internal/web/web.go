package web

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/axadrn/moin/internal/web/handler"
	"github.com/axadrn/moin/internal/web/middleware"
	"github.com/axadrn/moin/internal/web/model"
	"github.com/axadrn/moin/internal/web/routes"
	"github.com/axadrn/moin/internal/web/service"
)

func Run(ctx context.Context, opts model.Options) error {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()

	host := listener.Addr().String()
	bootToken := rand.Text()
	sessionToken := rand.Text()
	csrfToken := rand.Text()

	runCtx, stop := context.WithCancel(ctx)
	defer stop()

	runnerSvc := service.NewRunner(runCtx, opts.Binary, opts.Commands)
	defer runnerSvc.Close()

	statusSvc := service.NewStatus(opts, runnerSvc)
	runnerSvc.SetOnChange(func(args []string, ok bool) {
		statusSvc.Invalidate()
		if !ok {
			return
		}
		if server, app, kind, clear, tracked := pendingChangeKind(args); tracked {
			if clear {
				statusSvc.ClearPendingChanges(server, app)
			} else {
				statusSvc.RecordPendingChange(server, app, kind)
			}
		}
	})
	h := handler.New(runnerSvc, statusSvc, csrfToken, stop)
	sec := middleware.NewSecurity(host, bootToken, sessionToken, csrfToken)
	server := &http.Server{
		Handler:           routes.New(h, sec),
		ReadHeaderTimeout: 10 * time.Second,
	}

	url := "http://" + host + "/?token=" + bootToken
	if opts.Stdout != nil {
		fmt.Fprintf(opts.Stdout, "%s\nCtrl+C stops it.\n", url)
	}
	if !opts.NoOpen {
		openBrowser(url)
	}

	go func() {
		overview := statusSvc.Overview(runCtx, false, false)
		if len(overview.Apps) > 0 {
			_, _ = statusSvc.AppDetail(runCtx, overview.Apps[0].Server, overview.Apps[0].Name, false)
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()

	select {
	case err := <-errCh:
		return err
	case <-runCtx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
	return <-errCh
}

func pendingChangeKind(args []string) (server, app, kind string, clear, ok bool) {
	if len(args) < 2 {
		return "", "", "", false, false
	}
	switch args[0] + " " + args[1] {
	case "env set", "env rm":
		kind = "env"
	case "domain add", "domain rm":
		kind = "domains"
	case "password set", "password rm":
		kind = "password"
	case "app restart", "app start", "app deploy", "app rollback":
		clear = true
	default:
		return "", "", "", false, false
	}
	server, app = argFlag(args, "--server"), argFlag(args, "--app")
	if server == "" || app == "" {
		return "", "", "", false, false
	}
	return server, app, kind, clear, true
}

func argFlag(args []string, name string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			return ""
		}
		if args[i] == name && i+1 < len(args) {
			return args[i+1]
		}
		if len(args[i]) > len(name)+1 && args[i][:len(name)+1] == name+"=" {
			return args[i][len(name)+1:]
		}
	}
	return ""
}

func openBrowser(url string) {
	if os.Getenv("SSH_CONNECTION") != "" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return
		}
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err == nil {
		go cmd.Wait()
	}
}
