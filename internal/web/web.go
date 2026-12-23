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
	runnerSvc.SetOnChange(statusSvc.Invalidate)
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
