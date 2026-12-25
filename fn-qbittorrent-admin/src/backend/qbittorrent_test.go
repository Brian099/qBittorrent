package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func writeTestJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Errorf("encode test response: %v", err)
	}
}

func TestQBEngineVersionSessionAndStatsMapping(t *testing.T) {
	var mu sync.Mutex
	sawCookie := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/app/version":
			http.SetCookie(w, &http.Cookie{Name: "QBT_SID_19090", Value: "loop-session", Path: "/"})
			_, _ = w.Write([]byte("v5.3.1\n"))
		case "/api/v2/app/preferences":
			if c, err := r.Cookie("QBT_SID_19090"); err == nil && c.Value == "loop-session" {
				mu.Lock()
				sawCookie = true
				mu.Unlock()
			}
			writeTestJSON(t, w, map[string]any{
				"save_path":              "/vol1/1000/downloads",
				"dl_limit":               3072000,
				"up_limit":               2048000,
				"alt_dl_limit":           102400,
				"alt_up_limit":           51200,
				"listen_port":            51416,
				"random_port":            false,
				"dht":                    true,
				"lsd":                    true,
				"upnp":                   false,
				"queueing_enabled":       true,
				"max_active_downloads":   4,
				"max_active_uploads":     2,
				"add_stopped_enabled":    false,
				"incomplete_files_ext":   true,
				"temp_path_enabled":      true,
				"temp_path":              "/vol1/1000/incomplete",
				"bypass_local_auth":      true,
				"web_ui_address":         "127.0.0.1",
				"web_ui_port":            19090,
				"auto_tmm_enabled":       false,
				"torrent_stop_condition": 0,
			})
		case "/api/v2/sync/maindata":
			writeTestJSON(t, w, map[string]any{
				"server_state": map[string]any{
					"alltime_dl":           111111,
					"alltime_ul":           222222,
					"dl_info_data":         333,
					"up_info_data":         444,
					"dl_info_speed":        12345,
					"up_info_speed":        6789,
					"free_space_on_disk":   999999999,
					"use_alt_speed_limits": true,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	engine := newQBEngine(srv.URL)
	ctx := context.Background()
	version, err := engine.Version(ctx)
	if err != nil || version != "5.3.1" {
		t.Fatalf("Version = %q, %v", version, err)
	}
	session, err := engine.Session(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if session.Version != "5.3.1" || session.DownloadDir != "/vol1/1000/downloads" {
		t.Fatalf("bad version/save path: %+v", session)
	}
	if session.SpeedLimitDown != 3000 || !session.SpeedLimitDownEnabled || session.SpeedLimitUp != 2000 || !session.SpeedLimitUpEnabled {
		t.Fatalf("bad regular speed mapping: %+v", session)
	}
	if session.AltSpeedDown != 100 || session.AltSpeedUp != 50 || !session.AltSpeedEnabled {
		t.Fatalf("bad alternate speed mapping: %+v", session)
	}
	if session.PeerPort != 51416 || session.PeerPortRandomOnStart || !session.DHTEnabled || !session.LPDEnabled || session.PortForwardingEnabled {
		t.Fatalf("bad network mapping: %+v", session)
	}
	if !session.DownloadQueueEnabled || session.DownloadQueueSize != 4 || !session.SeedQueueEnabled || session.SeedQueueSize != 2 {
		t.Fatalf("bad queue mapping: %+v", session)
	}
	if !session.StartAddedTorrents || session.RenamePartialFiles || !session.IncompleteDirEnabled || session.IncompleteDir != "/vol1/1000/incomplete" {
		t.Fatalf("bad misc mapping: %+v", session)
	}
	stats, err := engine.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.DownloadSpeed != 12345 || stats.UploadSpeed != 6789 {
		t.Fatalf("bad speeds: %+v", stats)
	}
	if stats.CumulativeStats.DownloadedBytes != 111111 || stats.CumulativeStats.UploadedBytes != 222222 {
		t.Fatalf("bad cumulative stats: %+v", stats.CumulativeStats)
	}
	if stats.CurrentStats.DownloadedBytes != 333 || stats.CurrentStats.UploadedBytes != 444 {
		t.Fatalf("bad current stats: %+v", stats.CurrentStats)
	}
	mu.Lock()
	cookieOK := sawCookie
	mu.Unlock()
	if !cookieOK {
		t.Fatal("qBittorrent loopback session cookie was not retained between requests")
	}
}

func TestNormalizeQBState(t *testing.T) {
	cases := []struct {
		state     string
		status    int
		errCode   int
		stalled   bool
		nonEmptyE bool
	}{
		{"error", 0, 1, false, true},
		{"missingFiles", 0, 2, false, true},
		{"stoppedDL", 0, 0, false, false},
		{"stoppedUP", 0, 0, false, false},
		{"pausedDL", 0, 0, false, false},
		{"pausedUP", 0, 0, false, false},
		{"checkingDL", 2, 0, false, false},
		{"checkingUP", 2, 0, false, false},
		{"checkingResumeData", 2, 0, false, false},
		{"queuedDL", 3, 0, false, false},
		{"queuedUP", 5, 0, false, false},
		{"downloading", 4, 0, false, false},
		{"forcedDL", 4, 0, false, false},
		{"metaDL", 4, 0, false, false},
		{"forcedMetaDL", 4, 0, false, false},
		{"allocating", 4, 0, false, false},
		{"moving", 4, 0, false, false},
		{"stalledDL", 4, 0, true, false},
		{"uploading", 6, 0, false, false},
		{"forcedUP", 6, 0, false, false},
		{"stalledUP", 6, 0, true, false},
		{"unknown", 0, 0, false, false},
	}
	for _, tc := range cases {
		status, errCode, errText, stalled := normalizeQBState(tc.state)
		if status != tc.status || errCode != tc.errCode || stalled != tc.stalled || (errText != "") != tc.nonEmptyE {
			t.Errorf("state %q => status=%d err=%d text=%q stalled=%v", tc.state, status, errCode, errText, stalled)
		}
	}
}

func TestNormalizeQBTorrentFields(t *testing.T) {
	hash := "2d031236376d7fe5b2fe3d456857151c8ad3d033"
	raw := qbRawTorrent{
		Hash: hash, Name: "example.bin", State: "stalledDL",
		Progress: 0.25, Size: 1000, TotalSize: 2000, AmountLeft: 750,
		DlSpeed: 123, UpSpeed: 45, Ratio: 1.5, Eta: 60,
		NumSeeds: 2, NumLeechs: 3, AddedOn: 100, LastActivity: 200, CompletionOn: -1,
		SavePath: "/vol1/1000/tr", Downloaded: 250, Uploaded: 500,
	}
	got := normalizeQBTorrent(raw)
	if got.ID != hash || got.HashString != hash || got.Name != raw.Name {
		t.Fatalf("bad identity: %+v", got)
	}
	if got.Status != 4 || got.Error != 0 || got.ErrorString != "" || !got.IsStalled || got.IsFinished {
		t.Fatalf("bad state: %+v", got)
	}
	if got.PercentDone != 0.25 || got.TotalSize != 2000 || got.SizeWhenDone != 1000 || got.LeftUntilDone != 750 {
		t.Fatalf("bad sizes/progress: %+v", got)
	}
	if got.RateDownload != 123 || got.RateUpload != 45 || got.UploadRatio != 1.5 || got.ETA != 60 {
		t.Fatalf("bad transfer values: %+v", got)
	}
	if got.PeersConnected != 5 || got.PeersSendingToUs != 2 || got.PeersGettingFromUs != 3 {
		t.Fatalf("bad peer mapping: %+v", got)
	}
	if got.DownloadedEver != 250 || got.UploadedEver != 500 || got.DownloadDir != "/vol1/1000/tr" || got.AddedDate != 100 || got.ActivityDate != 200 || got.DoneDate != -1 {
		t.Fatalf("bad metadata mapping: %+v", got)
	}
	raw.State = "missingFiles"
	raw.Progress = 1
	got = normalizeQBTorrent(raw)
	if got.Status != 0 || got.Error != 2 || got.ErrorString == "" || !got.IsFinished || got.IsStalled {
		t.Fatalf("bad error mapping: %+v", got)
	}
	raw.Hash = ""
	raw.InfohashV2 = strings.Repeat("c", 64)
	if got := normalizeQBTorrent(raw); got.ID != raw.InfohashV2 {
		t.Fatalf("v2 hash fallback failed: %+v", got)
	}
}

func testTorrentBytes(t *testing.T) (torrent, info []byte, infoHash string) {
	t.Helper()
	info = []byte("d6:lengthi1e4:name6:sample12:piece lengthi16384e6:pieces20:")
	info = append(info, bytes.Repeat([]byte{'a'}, 20)...)
	info = append(info, 'e')
	torrent = append([]byte("d4:info"), info...)
	torrent = append(torrent, 'e')
	sum := sha1.Sum(info)
	return torrent, info, hex.EncodeToString(sum[:])
}

func TestTorrentInfoHashAndMagnetParsing(t *testing.T) {
	torrent, info, want := testTorrentBytes(t)
	if got := torrentInfoHash(torrent); got != want {
		t.Fatalf("torrentInfoHash = %q want %q", got, want)
	}
	if got := torrentInfoHash(info); got != "" {
		t.Fatalf("non-torrent metadata must not be treated as a full torrent: %q", got)
	}
	if got := torrentInfoHash([]byte("not-bencode")); got != "" {
		t.Fatalf("malformed input returned %q", got)
	}
	if got := torrentInfoHash([]byte("d4:infod6:lengthi1e")); got != "" {
		t.Fatalf("truncated torrent returned %q", got)
	}
	wantHash := "2d031236376d7fe5b2fe3d456857151c8ad3d033"
	if got := magnetInfoHash("magnet:?xt=urn:btih:" + strings.ToUpper(wantHash) + "&dn=Hello%20World"); strings.ToLower(got) != wantHash {
		t.Fatalf("hex magnet hash = %q", got)
	}
	raw, _ := hex.DecodeString(wantHash)
	b32 := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	if got := magnetInfoHash("magnet:?xt=urn:btih:" + b32); got != wantHash {
		t.Fatalf("base32 magnet hash = %q", got)
	}
	if got := magnetDisplayName("magnet:?xt=urn:btih:" + wantHash + "&dn=Hello%20World"); got != "Hello World" {
		t.Fatalf("magnet display name = %q", got)
	}
	if got := magnetInfoHash("https://example.invalid/file.torrent"); got != "" {
		t.Fatalf("non-magnet returned %q", got)
	}
}

func TestQBSetDownloadDirAndReadback(t *testing.T) {
	var mu sync.Mutex
	savePath := "/old"
	ignoreWrites := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/app/setPreferences":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			_ = r.ParseForm()
			var changes map[string]any
			if err := json.Unmarshal([]byte(r.FormValue("json")), &changes); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			if !ignoreWrites {
				if value, ok := changes["save_path"].(string); ok {
					savePath = value
				}
			}
			mu.Unlock()
		case "/api/v2/app/preferences":
			mu.Lock()
			writeTestJSON(t, w, map[string]any{"save_path": savePath})
			mu.Unlock()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	engine := newQBEngine(srv.URL)
	target := "/vol1/1000/下载"
	if err := engine.SetDownloadDir(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := savePath
	mu.Unlock()
	if got != target {
		t.Fatalf("save_path = %q want %q", got, target)
	}
	mu.Lock()
	ignoreWrites = true
	mu.Unlock()
	if err := engine.SetDownloadDir(context.Background(), target+"/other"); err == nil {
		t.Fatal("readback mismatch must be reported")
	}
}

func TestQBSetSpeedLimitsPersistsAndAltModeIsIdempotent(t *testing.T) {
	var mu sync.Mutex
	prefs := qbPreferences{DlLimit: 0, UpLimit: 0, AltDlLimit: 10240, AltUpLimit: 10240, SavePath: "/vol1/1000/downloads"}
	altMode := false
	modeSetCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/app/preferences":
			mu.Lock()
			copy := prefs
			mu.Unlock()
			writeTestJSON(t, w, copy)
		case "/api/v2/app/setPreferences":
			_ = r.ParseForm()
			var changes map[string]int64
			if err := json.Unmarshal([]byte(r.FormValue("json")), &changes); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			for k, v := range changes {
				switch k {
				case "dl_limit":
					prefs.DlLimit = v
				case "up_limit":
					prefs.UpLimit = v
				case "alt_dl_limit":
					prefs.AltDlLimit = v
				case "alt_up_limit":
					prefs.AltUpLimit = v
				}
			}
			mu.Unlock()
		case "/api/v2/transfer/speedLimitsMode":
			mu.Lock()
			mode := "0"
			if altMode {
				mode = "1"
			}
			mu.Unlock()
			_, _ = w.Write([]byte(mode))
		case "/api/v2/transfer/setSpeedLimitsMode":
			_ = r.ParseForm()
			mu.Lock()
			altMode = r.FormValue("mode") == "1"
			modeSetCalls++
			mu.Unlock()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	engine := newQBEngine(srv.URL)
	ctx := context.Background()
	down, up, altDown, altUp := int64(3000), int64(2000), int64(100), int64(50)
	yes, no := true, false
	update := speedSettingsRequest{
		SpeedLimitDown: &down, SpeedLimitDownEnabled: &yes,
		SpeedLimitUp: &up, SpeedLimitUpEnabled: &yes,
		AltSpeedDown: &altDown, AltSpeedUp: &altUp, AltSpeedEnabled: &yes,
	}
	if err := engine.SetSpeedLimits(ctx, update); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if prefs.DlLimit != 3072000 || prefs.UpLimit != 2048000 || prefs.AltDlLimit != 102400 || prefs.AltUpLimit != 51200 || !altMode || modeSetCalls != 1 {
		t.Fatalf("unexpected state after update: prefs=%+v alt=%v calls=%d", prefs, altMode, modeSetCalls)
	}
	mu.Unlock()
	// Saving the same form again must not toggle the mode back off.
	if err := engine.SetSpeedLimits(ctx, update); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if !altMode || modeSetCalls != 1 {
		t.Fatalf("idempotent save changed alternate mode: alt=%v calls=%d", altMode, modeSetCalls)
	}
	mu.Unlock()
	// Disabling a regular limit sends 0 (qBittorrent's unlimited value), and
	// leaving alternate mode turns it off once.
	disableAlt := false
	update2 := speedSettingsRequest{SpeedLimitDown: &down, SpeedLimitDownEnabled: &no, AltSpeedEnabled: &disableAlt}
	if err := engine.SetSpeedLimits(ctx, update2); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if prefs.DlLimit != 0 || prefs.UpLimit != 2048000 || altMode || modeSetCalls != 2 {
		t.Fatalf("unexpected state after disabling: prefs=%+v alt=%v calls=%d", prefs, altMode, modeSetCalls)
	}
	mu.Unlock()
}

type capturedAdd struct {
	savepath string
	stopped  string
	urls     string
	fileName string
	fileData []byte
}

func newQBAddTestServer(t *testing.T, expectedHash string, status int, response string, captured *capturedAdd) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/torrents/add":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data;") {
				http.Error(w, "not multipart", http.StatusUnsupportedMediaType)
				return
			}
			if err := r.ParseMultipartForm(4 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			captured.savepath = r.FormValue("savepath")
			captured.stopped = r.FormValue("stopped")
			captured.urls = r.FormValue("urls")
			if file, header, err := r.FormFile("torrents"); err == nil {
				captured.fileName = header.Filename
				captured.fileData, _ = io.ReadAll(file)
				_ = file.Close()
			}
			w.WriteHeader(status)
			_, _ = w.Write([]byte(response))
		case "/api/v2/torrents/info":
			hashes := r.URL.Query().Get("hashes")
			if expectedHash == "" || !strings.Contains(hashes, expectedHash) {
				writeTestJSON(t, w, []any{})
				return
			}
			writeTestJSON(t, w, []map[string]any{{
				"hash": expectedHash, "name": "sample.bin", "state": "downloading", "progress": 0.5,
			}})
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestQBAddTorrentFileUpload(t *testing.T) {
	torrent, _, expectedHash := testTorrentBytes(t)
	var captured capturedAdd
	srv := newQBAddTestServer(t, expectedHash, http.StatusOK, `{"added_torrent_ids":["`+expectedHash+`"],"failure_count":0,"pending_count":0,"success_count":1}`, &captured)
	defer srv.Close()
	engine := newQBEngine(srv.URL)
	result, err := engine.AddTorrent(context.Background(), engineAddRequest{
		Metainfo: torrent, FileName: "sample.torrent", DownloadDir: "/vol1/1000/downloads", Paused: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "added" || result.Torrent.ID != expectedHash || result.Torrent.Name != "sample.bin" {
		t.Fatalf("unexpected add result: %+v", result)
	}
	if captured.savepath != "/vol1/1000/downloads" || captured.stopped != "true" || captured.urls != "" {
		t.Fatalf("unexpected multipart fields: %+v", captured)
	}
	if captured.fileName != "sample.torrent" || !bytes.Equal(captured.fileData, torrent) {
		t.Fatalf("uploaded torrent was altered: name=%q bytes=%d", captured.fileName, len(captured.fileData))
	}
}

func TestQBAddTorrentMagnetAndDuplicate(t *testing.T) {
	hash := "0123456789abcdef0123456789abcdef01234567"
	source := "magnet:?xt=urn:btih:" + hash + "&dn=probe-magnet"
	ctx := context.Background()

	var captured capturedAdd
	srv := newQBAddTestServer(t, hash, http.StatusOK, `{"added_torrent_ids":["`+hash+`"],"failure_count":0,"pending_count":0,"success_count":1}`, &captured)
	result, err := newQBEngine(srv.URL).AddTorrent(ctx, engineAddRequest{Source: source, DownloadDir: "/vol1/1000/downloads"})
	srv.Close()
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "added" || result.Torrent.ID != hash || result.Torrent.Name != "sample.bin" {
		t.Fatalf("unexpected magnet result: %+v", result)
	}
	if captured.urls != source || captured.stopped != "false" || captured.savepath != "/vol1/1000/downloads" || captured.fileData != nil {
		t.Fatalf("unexpected magnet fields: %+v", captured)
	}

	var duplicateCapture capturedAdd
	dup := newQBAddTestServer(t, hash, http.StatusConflict, "Conflict", &duplicateCapture)
	defer dup.Close()
	result, err = newQBEngine(dup.URL).AddTorrent(ctx, engineAddRequest{Source: source, DownloadDir: "/vol1/1000/downloads"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "duplicate" || result.Torrent.ID != hash || result.Torrent.Name != "sample.bin" || result.Torrent.HashString != hash {
		t.Fatalf("unexpected duplicate result: %+v", result)
	}
}

func TestQBAddTorrentRejectedByAPI(t *testing.T) {
	var captured capturedAdd
	srv := newQBAddTestServer(t, "", http.StatusBadRequest, "Bad Data", &captured)
	defer srv.Close()
	_, err := newQBEngine(srv.URL).AddTorrent(context.Background(), engineAddRequest{Source: "magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567"})
	var apiErr *QBAPIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected typed 400 error, got %v", err)
	}
}

func TestQBAddTorrentURLPendingFindsNewTorrent(t *testing.T) {
	oldHash := strings.Repeat("1", 40)
	newHash := strings.Repeat("2", 40)
	var captured capturedAdd
	infoCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/torrents/add":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			captured.urls = r.FormValue("urls")
			captured.savepath = r.FormValue("savepath")
			captured.stopped = r.FormValue("stopped")
			writeTestJSON(t, w, map[string]any{
				"added_torrent_ids": []string{}, "failure_count": 0, "pending_count": 1, "success_count": 0,
			})
		case "/api/v2/torrents/info":
			infoCalls++
			items := []map[string]any{{"hash": oldHash, "name": "existing.bin", "state": "stalledUP"}}
			if infoCalls > 1 {
				items = append(items, map[string]any{"hash": newHash, "name": "fetched-file.bin", "state": "metaDL"})
			}
			writeTestJSON(t, w, items)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	source := "http://192.0.2.10/files/test.torrent"
	result, err := newQBEngine(srv.URL).AddTorrent(context.Background(), engineAddRequest{Source: source, DownloadDir: "/vol1/1000/qb-downloads"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "added" || result.Torrent.ID != newHash || result.Torrent.Name != "fetched-file.bin" || result.Torrent.HashString != newHash {
		t.Fatalf("unexpected pending URL result: %+v", result)
	}
	if captured.urls != source || captured.savepath != "/vol1/1000/qb-downloads" || captured.stopped != "false" {
		t.Fatalf("unexpected fields: %+v", captured)
	}
	if infoCalls < 2 {
		t.Fatalf("expected before/after torrent list snapshots, got %d calls", infoCalls)
	}
}

func TestQBTorrentActionMapsToExpectedEndpoint(t *testing.T) {
	id1 := strings.Repeat("a", 40)
	id2 := strings.Repeat("b", 40)
	cases := []struct {
		action      string
		path        string
		deleteFiles string
	}{
		{"start", "/api/v2/torrents/start", ""},
		{"stop", "/api/v2/torrents/stop", ""},
		{"verify", "/api/v2/torrents/recheck", ""},
		{"reannounce", "/api/v2/torrents/reannounce", ""},
		{"remove", "/api/v2/torrents/delete", "false"},
		{"remove-data", "/api/v2/torrents/delete", "true"},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			var gotPath, gotHashes, gotDelete string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				gotPath = r.URL.Path
				gotHashes = r.FormValue("hashes")
				gotDelete = r.FormValue("deleteFiles")
			}))
			defer srv.Close()
			if err := newQBEngine(srv.URL).TorrentAction(context.Background(), []string{id1, id2}, tc.action); err != nil {
				t.Fatal(err)
			}
			if gotPath != tc.path || gotHashes != id1+"|"+id2 || gotDelete != tc.deleteFiles {
				t.Fatalf("action %s => path=%q hashes=%q deleteFiles=%q", tc.action, gotPath, gotHashes, gotDelete)
			}
		})
	}
	engine := newQBEngine("http://127.0.0.1:1")
	if err := engine.TorrentAction(context.Background(), []string{"not-a-hash"}, "start"); err == nil {
		t.Fatal("invalid id must be rejected")
	}
	if err := engine.TorrentAction(context.Background(), []string{id1}, "explode"); err == nil {
		t.Fatal("unsupported action must be rejected")
	}
}

func TestQBAPIErrorIsTyped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Forbidden", http.StatusForbidden)
	}))
	defer srv.Close()
	_, err := newQBEngine(srv.URL).Version(context.Background())
	var apiErr *QBAPIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden || apiErr.Path != "/app/version" {
		t.Fatalf("unexpected error: %#v", err)
	}
}

func TestValidTorrentID(t *testing.T) {
	for _, id := range []string{strings.Repeat("a", 40), strings.Repeat("0123456789abcdef", 4)} {
		if !validTorrentID(id) {
			t.Fatalf("valid id rejected: %s", id)
		}
	}
	for _, id := range []string{"", "abc", strings.Repeat("z", 40), strings.Repeat("a", 41), strings.Repeat("a", 64) + "b"} {
		if validTorrentID(id) {
			t.Fatalf("invalid id accepted: %q", id)
		}
	}
	_ = strconv.IntSize
}
