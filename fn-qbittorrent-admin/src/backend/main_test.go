package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticUsesGatewayPrefix(t *testing.T) {
	app, err := newApp(serverConfig{Prefix: "/app/qbittorrent-admin", AppName: "qbittorrent-admin", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/app/qbittorrent-admin/", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "qBittorrent") {
		t.Fatalf("index was not served: %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("CSP missing")
	}
	asset := httptest.NewRecorder()
	app.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/app/qbittorrent-admin/assets/app.js", nil))
	if asset.Code != http.StatusOK || !strings.Contains(asset.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("asset was not served: %d %q", asset.Code, asset.Header().Get("Content-Type"))
	}
	redirect := httptest.NewRecorder()
	app.ServeHTTP(redirect, httptest.NewRequest(http.MethodGet, "/app/qbittorrent-admin", nil))
	if redirect.Code != http.StatusTemporaryRedirect || !strings.HasSuffix(redirect.Header().Get("Location"), "/") {
		t.Fatalf("missing trailing slash should redirect: %d %q", redirect.Code, redirect.Header().Get("Location"))
	}
}

func TestStaticRejectsTraversalAndUnknownFiles(t *testing.T) {
	app, err := newApp(serverConfig{Prefix: "/app/qbittorrent-admin", AppName: "qbittorrent-admin", Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/app/qbittorrent-admin/assets/../../etc/passwd",
		"/app/qbittorrent-admin/assets/../app.js",
		"/app/qbittorrent-admin/secret.json",
	} {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "root:") {
			t.Fatalf("path traversal leaked data for %s", path)
		}
	}
}

func TestAPIRequiresGatewayIdentityAndSameOriginMarker(t *testing.T) {
	app := &App{cfg: serverConfig{Prefix: "/app/qbittorrent-admin", AppName: "qbittorrent-admin", Version: "test"}}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/qbittorrent-admin/api/state", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing gateway headers should be 401, got %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/app/qbittorrent-admin/api/state", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Username", "brian")
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin should be rejected, got %d", rec.Code)
	}
	// Admin passes authorization and reaches the mutation checks; the engine is
	// deliberately nil because a missing same-origin marker must stop first.
	req = httptest.NewRequest(http.MethodPost, "/app/qbittorrent-admin/api/settings/download-dir", strings.NewReader(`{"path":"/vol1/x"}`))
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Username", "brian")
	req.Header.Set("X-Trim-Isadmin", "true")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing X-Requested-With must fail, got %d", rec.Code)
	}
	// A stale Transmission marker is not accepted by the QB admin app.
	req = httptest.NewRequest(http.MethodPost, "/app/qbittorrent-admin/api/settings/download-dir", strings.NewReader(`{"path":"/vol1/x"}`))
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Username", "brian")
	req.Header.Set("X-Trim-Isadmin", "true")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "transmission-admin")
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("legacy Transmission marker must be rejected, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/app/qbittorrent-admin/api/settings/download-dir", strings.NewReader(`not-json`))
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Username", "brian")
	req.Header.Set("X-Trim-Isadmin", "true")
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("X-Requested-With", "qbittorrent-admin")
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("non-JSON mutation must be 415, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/app/qbittorrent-admin/api/settings/download-dir", strings.NewReader(`not-json`))
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Username", "brian")
	req.Header.Set("X-Trim-Isadmin", "true")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "qbittorrent-admin")
	rec = httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed admin JSON should reach handler and return 400, got %d", rec.Code)
	}
}

func TestHealthUsesQBittorrentVersion(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/app/version" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("v5.3.1\n"))
	}))
	defer fake.Close()
	app, err := newApp(serverConfig{Prefix: "/app/qbittorrent-admin", AppName: "qbittorrent-admin", Version: "test", WebUITarget: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/qbittorrent-admin/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"qbittorrent":"5.3.1"`) || strings.Contains(strings.ToLower(body), "transmission") {
		t.Fatalf("unexpected health response: %s", body)
	}
}

func TestHealthReturns503WhenQBUnavailable(t *testing.T) {
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "starting", http.StatusServiceUnavailable)
	}))
	defer fake.Close()
	app, err := newApp(serverConfig{Prefix: "/app/qbittorrent-admin", AppName: "qbittorrent-admin", Version: "test", WebUITarget: fake.URL})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/qbittorrent-admin/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("healthz should be unavailable: %d %s", rec.Code, rec.Body.String())
	}
}

func TestGatewayUserParsing(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Username", "brian")
	req.Header.Set("X-Trim-Isadmin", "true")
	u, ok := gatewayUserFromRequest(req)
	if !ok || u.UID != 1000 || u.Username != "brian" || !u.IsAdmin {
		t.Fatalf("bad parse: %+v %v", u, ok)
	}
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	if _, ok := gatewayUserFromRequest(req); ok {
		t.Fatal("missing headers must not identify a user")
	}
	req.Header.Set("X-Trim-Userid", "not-a-number")
	if _, ok := gatewayUserFromRequest(req); ok {
		t.Fatal("invalid UID must not identify a user")
	}
}

func TestCleanLogicalPath(t *testing.T) {
	if got := cleanLogicalPath("/vol1/a/../b/"); got != "/vol1/b" {
		t.Fatalf("got %q", got)
	}
	for _, p := range []string{"", "relative", "vol1/a", "/vol1\x00x"} {
		if got := cleanLogicalPath(p); got != "" {
			t.Fatalf("%q should be rejected, got %q", p, got)
		}
	}
}

func TestLoadServerConfigUsesQBIdentity(t *testing.T) {
	for _, k := range []string{"QB_ADMIN_DATA_DIR", "QB_ADMIN_PREFIX", "QB_ADMIN_APP_VERSION", "QB_ADMIN_SOCKET", "QB_ADMIN_WEBUI_TARGET", "QB_ADMIN_MANAGED_DOWNLOAD_DIR", "QB_ADMIN_WEB_DIR", "TRIM_PKGVAR", "TRIM_APPNAME", "TRIM_APPVER", "TRIM_APPDEST"} {
		t.Setenv(k, "")
	}
	cfg := loadServerConfig()
	if cfg.Prefix != "/app/qbittorrent-admin" || cfg.AppName != "qbittorrent-admin" || cfg.SocketPath != "app.sock" || cfg.WebUITarget != "127.0.0.1:19090" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	t.Setenv("QB_ADMIN_DATA_DIR", "/vol2/@appdata/qbittorrent-admin")
	t.Setenv("QB_ADMIN_PREFIX", "/app/custom-qb/")
	t.Setenv("QB_ADMIN_WEBUI_TARGET", "http://127.0.0.1:19999")
	t.Setenv("TRIM_APPDEST", "/var/apps/qbittorrent-admin/target")
	t.Setenv("TRIM_APPNAME", "ignored-because-default-is-qb-admin")
	t.Setenv("QB_ADMIN_APP_VERSION", "1.2.3")
	cfg = loadServerConfig()
	if cfg.Prefix != "/app/custom-qb" || cfg.AppName != "ignored-because-default-is-qb-admin" || cfg.Version != "1.2.3" || cfg.WebUITarget != "http://127.0.0.1:19999" || cfg.SocketPath != filepath.Join("/var/apps/qbittorrent-admin/target", "app.sock") || cfg.ManagedDownloadDir != filepath.Join("/vol2/@appdata/qbittorrent-admin", "downloads") {
		t.Fatalf("unexpected overrides: %+v", cfg)
	}
}
