package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed web
var embeddedWeb embed.FS

type serverConfig struct {
	Prefix             string
	AppName            string
	Version            string
	SocketPath         string
	WebUITarget        string
	DataDir            string
	ManagedDownloadDir string
	WebOverride        string
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func loadServerConfig() serverConfig {
	dataDir := envOr("QB_ADMIN_DATA_DIR", envOr("TRIM_PKGVAR", "/tmp/qbittorrent-admin-data"))
	return serverConfig{
		Prefix:             strings.TrimRight(envOr("QB_ADMIN_PREFIX", "/app/qbittorrent-admin"), "/"),
		AppName:            envOr("TRIM_APPNAME", "qbittorrent-admin"),
		Version:            envOr("QB_ADMIN_APP_VERSION", envOr("TRIM_APPVER", "dev")),
		SocketPath:         envOr("QB_ADMIN_SOCKET", filepath.Join(envOr("TRIM_APPDEST", "."), "app.sock")),
		WebUITarget:        envOr("QB_ADMIN_WEBUI_TARGET", defaultQBWebUITarget),
		DataDir:            dataDir,
		ManagedDownloadDir: envOr("QB_ADMIN_MANAGED_DOWNLOAD_DIR", filepath.Join(dataDir, "downloads")),
		WebOverride:        strings.TrimSpace(os.Getenv("QB_ADMIN_WEB_DIR")),
	}
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "init-config" {
		if err := runInitConfig(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "init-config:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		if err := runServer(loadServerConfig()); err != nil {
			log.Printf("server stopped with error: %v", err)
			os.Exit(1)
		}
		return
	}
	// Also allow running the binary directly; the lifecycle script uses "serve".
	if err := runServer(loadServerConfig()); err != nil {
		log.Printf("server stopped with error: %v", err)
		os.Exit(1)
	}
}

// ---------------------------------------------------------------------------
// Gateway HTTP server

type App struct {
	cfg       serverConfig
	engine    Engine
	trim      *TrimClient
	web       fs.FS
	startedAt time.Time
}

func newApp(cfg serverConfig) (*App, error) {
	var web fs.FS
	if cfg.WebOverride != "" {
		web = os.DirFS(cfg.WebOverride)
	} else {
		sub, err := fs.Sub(embeddedWeb, "web")
		if err != nil {
			return nil, err
		}
		web = sub
	}
	return &App{
		cfg:       cfg,
		engine:    newQBEngine(cfg.WebUITarget),
		trim:      newTrimClient(cfg.AppName),
		web:       web,
		startedAt: time.Now(),
	}, nil
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")

	// The app socket is mode 0660 inside the app directory. Root (the fnOS
	// gateway) and this app's own uid may connect. Every other local account is
	// rejected before any header is trusted, so X-Trim-* cannot be forged by a
	// regular NAS user opening the socket directly.
	if uid, ok := peerUIDFromContext(r.Context()); ok && uid != 0 && uint64(uid) != uint64(os.Geteuid()) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "仅允许飞牛统一网关访问"})
		return
	}

	exactPrefix := strings.TrimRight(a.cfg.Prefix, "/")
	if r.URL.Path == exactPrefix {
		target := exactPrefix + "/"
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusTemporaryRedirect)
		return
	}

	rel, ok := a.relativePath(r.URL.Path)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}
	if rel == "/healthz" {
		a.handleHealth(w, r)
		return
	}
	if strings.HasPrefix(rel, "/api/") {
		a.handleAPI(w, r, rel)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	a.serveStatic(w, r, rel)
}

// relativePath strips the gateway prefix, while also accepting unprefixed
// paths for the case where a gateway build strips it before forwarding.
func (a *App) relativePath(p string) (string, bool) {
	prefix := strings.TrimRight(a.cfg.Prefix, "/")
	if strings.HasPrefix(p, prefix+"/") {
		return p[len(prefix):], true
	}
	if p == "/" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/assets/") ||
		strings.HasPrefix(p, "/vendor/") || p == "/healthz" || p == "/favicon.ico" || p == "/index.html" {
		return p, true
	}
	return "", false
}

func (a *App) serveStatic(w http.ResponseWriter, r *http.Request, rel string) {
	name := strings.TrimPrefix(rel, "/")
	if name == "" || strings.HasSuffix(name, "/") {
		name += "index.html"
	}
	if strings.Contains(name, "..") || strings.Contains(name, "\\") || strings.HasPrefix(name, "/") {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}
	var ext string
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		ext = strings.ToLower(name[i:])
	}
	contentTypes := map[string]string{
		".html": "text/html; charset=utf-8",
		".css":  "text/css; charset=utf-8",
		".js":   "text/javascript; charset=utf-8",
		".svg":  "image/svg+xml",
		".png":  "image/png",
		".ico":  "image/x-icon",
	}
	contentType, allowed := contentTypes[ext]
	if !allowed {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}
	data, err := fs.ReadFile(a.web, name)
	if err != nil {
		// Single-page app: any unknown non-asset path resolves to the shell.
		if ext == ".html" || !strings.Contains(name, ".") {
			if index, indexErr := fs.ReadFile(a.web, "index.html"); indexErr == nil {
				data = index
				contentType = "text/html; charset=utf-8"
				name = "index.html"
				err = nil
			}
		}
	}
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not found"})
		return
	}
	w.Header().Set("Content-Type", contentType)
	if ext == ".html" {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; base-uri 'self'; form-action 'self'")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	version, err := a.engine.Version(ctx)
	if err != nil {
		log.Printf("healthz: qBittorrent WebUI API not ready: %v", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "qBittorrent 内部服务尚未就绪"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"qbittorrent": version,
		"startedAt":   a.startedAt.Unix(),
	})
}

func runServer(cfg serverConfig) error {
	app, err := newApp(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.SocketPath), 0o755); err != nil {
		return err
	}
	_ = os.Remove(cfg.SocketPath)
	listener, err := net.Listen("unix", cfg.SocketPath)
	if err != nil {
		return fmt.Errorf("listen on gateway socket: %w", err)
	}
	defer os.Remove(cfg.SocketPath)
	if err := os.Chmod(cfg.SocketPath, 0o660); err != nil {
		listener.Close()
		return fmt.Errorf("chmod gateway socket: %w", err)
	}

	srv := &http.Server{
		Handler:           app,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return withPeerUID(ctx, c)
		},
		ErrorLog: log.Default(),
	}
	log.Printf("qbittorrent-admin gateway listening on %s (prefix %s, app %s, version %s, webui target %s)", cfg.SocketPath, cfg.Prefix, cfg.AppName, cfg.Version, cfg.WebUITarget)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(listener)
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
