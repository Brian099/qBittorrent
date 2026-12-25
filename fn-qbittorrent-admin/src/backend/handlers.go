package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type gatewayUser struct {
	UID      int64  `json:"uid"`
	Username string `json:"username"`
	IsAdmin  bool   `json:"isAdmin"`
}

func gatewayUserFromRequest(r *http.Request) (gatewayUser, bool) {
	uidText := strings.TrimSpace(r.Header.Get("X-Trim-Userid"))
	uid, err := strconv.ParseInt(uidText, 10, 64)
	if err != nil || uid < 0 || uidText == "" {
		return gatewayUser{}, false
	}
	return gatewayUser{
		UID:      uid,
		Username: strings.TrimSpace(r.Header.Get("X-Trim-Username")),
		IsAdmin:  strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Trim-Isadmin")), "true"),
	}, true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(value)
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": message})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	// Reject trailing data as well as the malformed objects rejected above.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("请求包含多余内容")
	}
	return nil
}

func ensureJSONMutation(w http.ResponseWriter, r *http.Request) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeAPIError(w, http.StatusUnsupportedMediaType, "请求必须使用 application/json")
		return false
	}
	if strings.TrimSpace(r.Header.Get("X-Requested-With")) != "qbittorrent-admin" {
		writeAPIError(w, http.StatusForbidden, "缺少同源请求标记")
		return false
	}
	return true
}

// cleanLogicalPath works in POSIX namespace semantics even when tests run on
// Windows. It is only used for comparison; paths are never joined to a local
// filesystem path by the HTTP layer.
func cleanLogicalPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || strings.ContainsRune(p, 0) || !strings.HasPrefix(p, "/") {
		return ""
	}
	return path.Clean(p)
}

func safeLanguage(language string) string {
	if language == "" || len(language) > 32 {
		return "zh-CN"
	}
	for _, r := range language {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return "zh-CN"
		}
	}
	return language
}

type directoryView struct {
	Path      string `json:"path"`
	Label     string `json:"label"`
	Name      string `json:"name"`
	IsCurrent bool   `json:"isCurrent"`
	FreeBytes *int64 `json:"freeBytes,omitempty"`
}

type sessionView struct {
	Version               string `json:"version"`
	DownloadDir           string `json:"downloadDir"`
	DownloadDirLabel      string `json:"downloadDirLabel"`
	DownloadDirAuthorized bool   `json:"downloadDirAuthorized"`
	DownloadDirManaged    bool   `json:"downloadDirManaged"`
	DownloadDirWritable   *bool  `json:"downloadDirWritable"`
	DownloadDirFreeBytes  *int64 `json:"downloadDirFreeBytes"`
	SpeedLimitDown        int64  `json:"speedLimitDown"`
	SpeedLimitDownEnabled bool   `json:"speedLimitDownEnabled"`
	SpeedLimitUp          int64  `json:"speedLimitUp"`
	SpeedLimitUpEnabled   bool   `json:"speedLimitUpEnabled"`
	AltSpeedDown          int64  `json:"altSpeedDown"`
	AltSpeedUp            int64  `json:"altSpeedUp"`
	AltSpeedEnabled       bool   `json:"altSpeedEnabled"`
	PeerPort              int    `json:"peerPort"`
	PeerPortRandomOnStart bool   `json:"peerPortRandomOnStart"`
	DHTEnabled            bool   `json:"dhtEnabled"`
	PortForwardingEnabled bool   `json:"portForwardingEnabled"`
	LPDEnabled            bool   `json:"lpdEnabled"`
	DownloadQueueEnabled  bool   `json:"downloadQueueEnabled"`
	DownloadQueueSize     int    `json:"downloadQueueSize"`
	SeedQueueEnabled      bool   `json:"seedQueueEnabled"`
	SeedQueueSize         int    `json:"seedQueueSize"`
	StartAddedTorrents    bool   `json:"startAddedTorrents"`
	RenamePartialFiles    bool   `json:"renamePartialFiles"`
	IncompleteDirEnabled  bool   `json:"incompleteDirEnabled"`
	IncompleteDir         string `json:"incompleteDir"`
}

type stateResponse struct {
	OK                 bool            `json:"ok"`
	App                appInfo         `json:"app"`
	User               gatewayUser     `json:"user"`
	Session            sessionView     `json:"session"`
	Stats              SessionStats    `json:"stats"`
	Torrents           []Torrent       `json:"torrents"`
	Directories        []directoryView `json:"directories"`
	ManagedDownloadDir string          `json:"managedDownloadDir"`
	Warnings           []string        `json:"warnings"`
}

type appInfo struct {
	Name            string `json:"name"`
	Version         string `json:"version"`
	QBittorrent     string `json:"qbittorrentVersion"`
	GatewayPrefix   string `json:"gatewayPrefix"`
	GatewayOnly     bool   `json:"gatewayOnly"`
	UpstreamVersion string `json:"upstreamVersion"`
	APITransport    string `json:"apiTransport"`
}

func (a *App) handleAPI(w http.ResponseWriter, r *http.Request, rel string) {
	user, ok := gatewayUserFromRequest(r)
	if !ok {
		writeAPIError(w, http.StatusUnauthorized, "未检测到飞牛登录用户，请从飞牛桌面或 App 打开本应用")
		return
	}
	if !user.IsAdmin {
		writeAPIError(w, http.StatusForbidden, "仅飞牛管理员可以使用 qBittorrent 管理面板")
		return
	}

	switch rel {
	case "/api/state":
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		a.apiState(w, r, user)
	case "/api/settings/download-dir":
		if !reqMethod(w, r, http.MethodPost) {
			return
		}
		if !ensureJSONMutation(w, r) {
			return
		}
		a.apiSetDownloadDir(w, r, user)
	case "/api/settings/speed":
		if !reqMethod(w, r, http.MethodPost) {
			return
		}
		if !ensureJSONMutation(w, r) {
			return
		}
		a.apiSetSpeed(w, r, user)
	case "/api/torrents/add":
		if !reqMethod(w, r, http.MethodPost) {
			return
		}
		if !ensureJSONMutation(w, r) {
			return
		}
		a.apiAddTorrent(w, r, user)
	case "/api/torrents/action":
		if !reqMethod(w, r, http.MethodPost) {
			return
		}
		if !ensureJSONMutation(w, r) {
			return
		}
		a.apiTorrentAction(w, r, user)
	default:
		writeAPIError(w, http.StatusNotFound, "接口不存在")
	}
}

func reqMethod(w http.ResponseWriter, r *http.Request, want string) bool {
	if r.Method == want {
		return true
	}
	w.Header().Set("Allow", want)
	writeAPIError(w, http.StatusMethodNotAllowed, "method not allowed")
	return false
}

func (a *App) apiState(w http.ResponseWriter, r *http.Request, user gatewayUser) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	language := safeLanguage(r.URL.Query().Get("language"))
	warnings := []string{}

	session, err := a.engine.Session(ctx)
	if err != nil {
		log.Printf("state: qBittorrent session failed: %v", err)
		writeAPIError(w, http.StatusServiceUnavailable, "qBittorrent 服务暂时不可用，请稍后重试")
		return
	}
	stats, err := a.engine.Stats(ctx)
	if err != nil {
		log.Printf("state: qBittorrent stats failed: %v", err)
		writeAPIError(w, http.StatusServiceUnavailable, "无法读取 qBittorrent 会话统计")
		return
	}
	torrents, err := a.engine.Torrents(ctx)
	if err != nil {
		log.Printf("state: qBittorrent torrent list failed: %v", err)
		writeAPIError(w, http.StatusServiceUnavailable, "无法读取 qBittorrent 任务列表")
		return
	}
	if torrents == nil {
		torrents = []Torrent{}
	}
	stats.TorrentCount = len(torrents)
	stats.ActiveTorrentCount = 0
	stats.PausedTorrentCount = 0
	for _, torrent := range torrents {
		if torrent.Status == 0 {
			stats.PausedTorrentCount++
		} else {
			stats.ActiveTorrentCount++
		}
	}

	shared, sharedErr := a.trim.SharedFolders(ctx)
	if sharedErr != nil {
		log.Printf("state: shared folders failed: %v", sharedErr)
		warnings = append(warnings, "暂时无法从飞牛读取已授权目录")
		shared = []string{}
	}

	cleanShared := make([]string, 0, len(shared))
	seen := map[string]bool{}
	for _, p := range shared {
		c := cleanLogicalPath(p)
		if c != "" && !seen[c] {
			seen[c] = true
			cleanShared = append(cleanShared, c)
		}
	}
	sort.Strings(cleanShared)

	current := cleanLogicalPath(session.DownloadDir)
	managed := cleanLogicalPath(a.cfg.ManagedDownloadDir)
	currentManaged := current != "" && current == managed
	currentAuthorized := slices.Contains(cleanShared, current)
	currentLabel := ""

	toConvert := append([]string{}, cleanShared...)
	if current != "" && !slices.Contains(toConvert, current) {
		toConvert = append(toConvert, current)
	}
	labels := map[string]string{}
	if converted, err := a.trim.ConvertPaths(ctx, toConvert, language); err != nil {
		log.Printf("state: convertPath failed: %v", err)
		warnings = append(warnings, "目录显示名称暂时无法从飞牛获取")
	} else {
		labels = converted
	}
	labelFor := func(p string) string {
		if p == managed {
			return "应用内部默认目录"
		}
		if semantic := strings.TrimSpace(labels[p]); semantic != "" {
			return semantic
		}
		base := path.Base(p)
		if base == "/" || base == "." || base == "" {
			return "已授权目录"
		}
		return base
	}
	currentLabel = labelFor(current)

	dirs := make([]directoryView, 0, len(cleanShared))
	for _, p := range cleanShared {
		d := directoryView{
			Path:      p,
			Label:     labelFor(p),
			Name:      path.Base(p),
			IsCurrent: p == current,
		}
		if free, err := a.engine.FreeSpace(ctx, p); err == nil {
			d.FreeBytes = &free
		}
		dirs = append(dirs, d)
	}

	var currentFree *int64
	if free, err := a.engine.FreeSpace(ctx, session.DownloadDir); err == nil {
		currentFree = &free
	}
	var currentWritable *bool
	if currentAuthorized {
		if acl, err := a.trim.CheckUserACL(ctx, user.UID, current); err == nil {
			currentWritable = &acl.Writable
		} else {
			log.Printf("state: checkUserACL failed: %v", err)
		}
	}

	out := stateResponse{
		OK: true,
		App: appInfo{
			Name:            a.cfg.AppName,
			Version:         a.cfg.Version,
			QBittorrent:     session.Version,
			GatewayPrefix:   a.cfg.Prefix,
			GatewayOnly:     true,
			UpstreamVersion: session.Version,
			APITransport:    "loopback",
		},
		User: user,
		Session: sessionView{
			Version:               session.Version,
			DownloadDir:           current,
			DownloadDirLabel:      currentLabel,
			DownloadDirAuthorized: currentAuthorized || currentManaged,
			DownloadDirManaged:    currentManaged,
			DownloadDirWritable:   currentWritable,
			DownloadDirFreeBytes:  currentFree,
			SpeedLimitDown:        session.SpeedLimitDown,
			SpeedLimitDownEnabled: session.SpeedLimitDownEnabled,
			SpeedLimitUp:          session.SpeedLimitUp,
			SpeedLimitUpEnabled:   session.SpeedLimitUpEnabled,
			AltSpeedDown:          session.AltSpeedDown,
			AltSpeedUp:            session.AltSpeedUp,
			AltSpeedEnabled:       session.AltSpeedEnabled,
			PeerPort:              session.PeerPort,
			PeerPortRandomOnStart: session.PeerPortRandomOnStart,
			DHTEnabled:            session.DHTEnabled,
			PortForwardingEnabled: session.PortForwardingEnabled,
			LPDEnabled:            session.LPDEnabled,
			DownloadQueueEnabled:  session.DownloadQueueEnabled,
			DownloadQueueSize:     session.DownloadQueueSize,
			SeedQueueEnabled:      session.SeedQueueEnabled,
			SeedQueueSize:         session.SeedQueueSize,
			StartAddedTorrents:    session.StartAddedTorrents,
			RenamePartialFiles:    session.RenamePartialFiles,
			IncompleteDirEnabled:  session.IncompleteDirEnabled,
			IncompleteDir:         session.IncompleteDir,
		},
		Stats:              *stats,
		Torrents:           torrents,
		Directories:        dirs,
		ManagedDownloadDir: managed,
		Warnings:           warnings,
	}
	writeJSON(w, http.StatusOK, out)
}

type downloadDirRequest struct {
	Path string `json:"path"`
}

func (a *App) apiSetDownloadDir(w http.ResponseWriter, r *http.Request, user gatewayUser) {
	var req downloadDirRequest
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	target := cleanLogicalPath(req.Path)
	if target == "" {
		writeAPIError(w, http.StatusBadRequest, "目录路径无效")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	folders, err := a.trim.SharedFolders(ctx)
	if err != nil {
		log.Printf("set download dir: shared folders failed: %v", err)
		writeAPIError(w, http.StatusBadGateway, "无法向飞牛确认目录授权，请稍后重试")
		return
	}
	clean := make([]string, 0, len(folders))
	for _, f := range folders {
		if c := cleanLogicalPath(f); c != "" {
			clean = append(clean, c)
		}
	}
	if !slices.Contains(clean, target) {
		writeAPIError(w, http.StatusForbidden, "该目录尚未通过飞牛目录选择器授权，请重新选择")
		return
	}
	acl, err := a.trim.CheckUserACL(ctx, user.UID, target)
	if err != nil {
		log.Printf("set download dir: checkUserACL failed: %v", err)
		writeAPIError(w, http.StatusBadGateway, "无法确认当前飞牛账号对该目录的写入权限，请稍后重试")
		return
	}
	if !acl.Writable {
		writeAPIError(w, http.StatusForbidden, "当前飞牛账号对该目录没有写入权限")
		return
	}
	if err := a.engine.SetDownloadDir(ctx, target); err != nil {
		log.Printf("set download dir: qBittorrent update failed: %v", err)
		writeAPIError(w, http.StatusBadGateway, "qBittorrent 无法保存下载目录，请稍后重试")
		return
	}
	log.Printf("download-dir updated by uid=%d", user.UID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "downloadDir": target})
}

type speedSettingsRequest struct {
	SpeedLimitDown        *int64 `json:"speedLimitDown"`
	SpeedLimitDownEnabled *bool  `json:"speedLimitDownEnabled"`
	SpeedLimitUp          *int64 `json:"speedLimitUp"`
	SpeedLimitUpEnabled   *bool  `json:"speedLimitUpEnabled"`
	AltSpeedDown          *int64 `json:"altSpeedDown"`
	AltSpeedUp            *int64 `json:"altSpeedUp"`
	AltSpeedEnabled       *bool  `json:"altSpeedEnabled"`
}

func validLimit(v int64) bool { return v >= 0 && v <= 1048576 }

func (a *App) apiSetSpeed(w http.ResponseWriter, r *http.Request, user gatewayUser) {
	var req speedSettingsRequest
	if err := decodeJSONBody(w, r, &req, 64<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	if req.SpeedLimitDown != nil && !validLimit(*req.SpeedLimitDown) {
		writeAPIError(w, http.StatusBadRequest, "下载限速需在 0–1048576 KB/s 之间")
		return
	}
	if req.SpeedLimitUp != nil && !validLimit(*req.SpeedLimitUp) {
		writeAPIError(w, http.StatusBadRequest, "上传限速需在 0–1048576 KB/s 之间")
		return
	}
	if req.AltSpeedDown != nil && !validLimit(*req.AltSpeedDown) {
		writeAPIError(w, http.StatusBadRequest, "备用下载限速无效")
		return
	}
	if req.AltSpeedUp != nil && !validLimit(*req.AltSpeedUp) {
		writeAPIError(w, http.StatusBadRequest, "备用上传限速无效")
		return
	}
	if req.SpeedLimitDown == nil && req.SpeedLimitDownEnabled == nil &&
		req.SpeedLimitUp == nil && req.SpeedLimitUpEnabled == nil &&
		req.AltSpeedDown == nil && req.AltSpeedUp == nil && req.AltSpeedEnabled == nil {
		writeAPIError(w, http.StatusBadRequest, "没有可保存的设置")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := a.engine.SetSpeedLimits(ctx, req); err != nil {
		log.Printf("speed settings: qBittorrent update failed: %v", err)
		writeAPIError(w, http.StatusBadGateway, "qBittorrent 无法保存速度设置")
		return
	}
	log.Printf("speed settings updated by uid=%d", user.UID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type addTorrentRequest struct {
	Source      string `json:"source"`
	Metainfo    string `json:"metainfo"`
	FileName    string `json:"fileName"`
	DownloadDir string `json:"downloadDir"`
	Paused      bool   `json:"paused"`
}

type torrentRef struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	HashString string `json:"hashString"`
}

func (a *App) apiAddTorrent(w http.ResponseWriter, r *http.Request, user gatewayUser) {
	var req addTorrentRequest
	if err := decodeJSONBody(w, r, &req, 24<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "请求过大或格式不正确")
		return
	}
	source := strings.TrimSpace(req.Source)
	metainfo := strings.TrimSpace(req.Metainfo)
	if source == "" && metainfo == "" {
		writeAPIError(w, http.StatusBadRequest, "请输入磁力链接、种子 URL，或选择 .torrent 文件")
		return
	}
	if source != "" && metainfo != "" {
		writeAPIError(w, http.StatusBadRequest, "链接与种子文件只能提供一种")
		return
	}
	params := engineAddRequest{DownloadDir: req.DownloadDir, Paused: req.Paused}
	if source != "" {
		if len(source) > 1<<20 {
			writeAPIError(w, http.StatusBadRequest, "链接过长")
			return
		}
		if !(strings.HasPrefix(source, "magnet:") || strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://")) {
			writeAPIError(w, http.StatusBadRequest, "仅支持磁力链接或 http(s) 种子地址")
			return
		}
		params.Source = source
	} else {
		if len(metainfo) > 24<<20 {
			writeAPIError(w, http.StatusBadRequest, ".torrent 文件过大")
			return
		}
		raw, err := base64.StdEncoding.DecodeString(metainfo)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, ".torrent 内容编码无效")
			return
		}
		if len(raw) < 2 || raw[0] != 'd' {
			writeAPIError(w, http.StatusBadRequest, "选择的文件不是有效的 .torrent 种子")
			return
		}
		params.Metainfo = raw
		fileName := strings.TrimSpace(req.FileName)
		if fileName == "" {
			fileName = "upload.torrent"
		}
		params.FileName = path.Base(strings.ReplaceAll(fileName, "\\", "/"))
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if strings.TrimSpace(req.DownloadDir) != "" {
		target := cleanLogicalPath(req.DownloadDir)
		if target == "" {
			writeAPIError(w, http.StatusBadRequest, "下载目录无效")
			return
		}
		allowed, err := a.isAllowedDownloadDir(ctx, target)
		if err != nil {
			writeAPIError(w, http.StatusBadGateway, "无法确认目录授权，请稍后重试")
			return
		}
		if !allowed {
			writeAPIError(w, http.StatusForbidden, "只能使用飞牛已授权的目录或当前目录")
			return
		}
		params.DownloadDir = target
	}

	result, err := a.engine.AddTorrent(ctx, params)
	if err != nil {
		var apiErr *QBAPIError
		if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusBadRequest || apiErr.StatusCode == http.StatusUnsupportedMediaType) {
			summary := strings.TrimSpace(apiErr.Body)
			if summary == "" {
				summary = "无效的种子或链接"
			}
			if len(summary) > 160 {
				summary = summary[:160]
			}
			writeAPIError(w, http.StatusBadRequest, "qBittorrent 拒绝了该任务："+summary)
			return
		}
		log.Printf("torrent-add failed: %v", err)
		writeAPIError(w, http.StatusBadGateway, "qBittorrent 暂时无法添加任务")
		return
	}
	log.Printf("torrent %s by uid=%d id=%s", result.Status, user.UID, result.Torrent.ID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": result.Status, "torrent": result.Torrent})
}

func (a *App) isAllowedDownloadDir(ctx context.Context, target string) (bool, error) {
	if target == cleanLogicalPath(a.cfg.ManagedDownloadDir) {
		return true, nil
	}
	folders, err := a.trim.SharedFolders(ctx)
	if err != nil {
		return false, err
	}
	for _, f := range folders {
		if cleanLogicalPath(f) == target {
			return true, nil
		}
	}
	return false, nil
}

type torrentActionRequest struct {
	IDs    []string `json:"ids"`
	Action string   `json:"action"`
}

func (a *App) apiTorrentAction(w http.ResponseWriter, r *http.Request, user gatewayUser) {
	var req torrentActionRequest
	if err := decodeJSONBody(w, r, &req, 256<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "请求格式不正确")
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > 10000 {
		writeAPIError(w, http.StatusBadRequest, "请选择至少一个任务")
		return
	}
	for _, id := range req.IDs {
		if !validTorrentID(id) {
			writeAPIError(w, http.StatusBadRequest, "任务 ID 无效")
			return
		}
	}
	switch req.Action {
	case "start", "stop", "verify", "reannounce", "remove", "remove-data":
	default:
		writeAPIError(w, http.StatusBadRequest, "不支持的任务操作")
		return
	}
	ids := make([]string, len(req.IDs))
	for i, id := range req.IDs {
		ids[i] = strings.ToLower(id)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if err := a.engine.TorrentAction(ctx, ids, req.Action); err != nil {
		log.Printf("torrent action %s failed: %v", req.Action, err)
		writeAPIError(w, http.StatusBadGateway, "qBittorrent 暂时无法执行该操作")
		return
	}
	log.Printf("torrent action=%s by uid=%d count=%d", req.Action, user.UID, len(ids))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
