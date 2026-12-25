package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultQBWebUITarget = "127.0.0.1:19090"

// QBAPIError is a non-2xx response from the loopback qBittorrent WebUI API.
type QBAPIError struct {
	StatusCode int
	Path       string
	Body       string
}

func (e *QBAPIError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 240 {
		body = body[:240]
	}
	return fmt.Sprintf("qBittorrent API %s returned HTTP %d: %s", e.Path, e.StatusCode, body)
}

// QBEngine is the official qbittorrent-nox WebUI API v2 implementation of
// Engine. It talks only to the configured loopback endpoint. qBittorrent is
// started with WebUI\LocalHostAuth=false and WebUI\Address=127.0.0.1, so this
// client authenticates by being a loopback peer; no qBittorrent username or
// password is configured. The cookie jar keeps qBittorrent's local session
// cookie across requests.
type QBEngine struct {
	baseURL string
	client  *http.Client
}

func newQBEngine(target string) *QBEngine {
	base := strings.TrimSpace(target)
	if base == "" {
		base = defaultQBWebUITarget
	}
	if !strings.Contains(base, "://") {
		base = "http://" + base
	}
	base = strings.TrimRight(base, "/")
	jar, _ := cookiejar.New(nil)
	transport := &http.Transport{Proxy: nil}
	return &QBEngine{
		baseURL: base,
		client: &http.Client{
			Jar:       jar,
			Timeout:   25 * time.Second,
			Transport: transport,
		},
	}
}

func (q *QBEngine) endpoint(path string) string {
	return q.baseURL + "/api/v2" + path
}

func (q *QBEngine) do(ctx context.Context, method, path string, body io.Reader, contentType string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, q.endpoint(path), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := q.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("qBittorrent API %s is unreachable: %w", path, err)
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if readErr != nil {
		return nil, fmt.Errorf("read qBittorrent API %s response: %w", path, readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return data, &QBAPIError{StatusCode: resp.StatusCode, Path: path, Body: string(data)}
	}
	return data, nil
}

func (q *QBEngine) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return q.do(ctx, http.MethodGet, path, nil, "")
}

func (q *QBEngine) getJSON(ctx context.Context, path string, out any) error {
	data, err := q.get(ctx, path, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode qBittorrent API %s: %w", path, err)
	}
	return nil
}

func (q *QBEngine) postForm(ctx context.Context, path string, values url.Values) ([]byte, error) {
	return q.do(ctx, http.MethodPost, path, strings.NewReader(values.Encode()), "application/x-www-form-urlencoded")
}

func (q *QBEngine) Version(ctx context.Context) (string, error) {
	data, err := q.get(ctx, "/app/version", nil)
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(string(data))
	version = strings.TrimPrefix(strings.TrimPrefix(version, "v"), "V")
	if version == "" {
		return "", errors.New("qBittorrent API returned an empty version")
	}
	return version, nil
}

type qbPreferences struct {
	SavePath           string `json:"save_path"`
	DlLimit            int64  `json:"dl_limit"`
	UpLimit            int64  `json:"up_limit"`
	AltDlLimit         int64  `json:"alt_dl_limit"`
	AltUpLimit         int64  `json:"alt_up_limit"`
	ListenPort         int    `json:"listen_port"`
	RandomPort         bool   `json:"random_port"`
	DHT                bool   `json:"dht"`
	LSD                bool   `json:"lsd"`
	UPnP               bool   `json:"upnp"`
	QueueingEnabled    bool   `json:"queueing_enabled"`
	MaxActiveDownloads int    `json:"max_active_downloads"`
	MaxActiveUploads   int    `json:"max_active_uploads"`
	AddStoppedEnabled  bool   `json:"add_stopped_enabled"`
	IncompleteFilesExt bool   `json:"incomplete_files_ext"`
	TempPathEnabled    bool   `json:"temp_path_enabled"`
	TempPath           string `json:"temp_path"`
	AutoTMMEnabled     bool   `json:"auto_tmm_enabled"`
	ByPassLocalAuth    bool   `json:"bypass_local_auth"`
	WebUIAddress       string `json:"web_ui_address"`
	WebUIPort          int    `json:"web_ui_port"`
}

type qbServerState struct {
	AlltimeDL         int64 `json:"alltime_dl"`
	AlltimeUL         int64 `json:"alltime_ul"`
	DlInfoData        int64 `json:"dl_info_data"`
	UpInfoData        int64 `json:"up_info_data"`
	DlInfoSpeed       int64 `json:"dl_info_speed"`
	UpInfoSpeed       int64 `json:"up_info_speed"`
	FreeSpaceOnDisk   int64 `json:"free_space_on_disk"`
	UseAltSpeedLimits bool  `json:"use_alt_speed_limits"`
}

type qbMainData struct {
	ServerState qbServerState `json:"server_state"`
}

func (q *QBEngine) preferences(ctx context.Context) (*qbPreferences, error) {
	var prefs qbPreferences
	if err := q.getJSON(ctx, "/app/preferences", &prefs); err != nil {
		return nil, err
	}
	return &prefs, nil
}

func (q *QBEngine) mainData(ctx context.Context) (*qbMainData, error) {
	var data qbMainData
	if err := q.getJSON(ctx, "/sync/maindata", &data); err != nil {
		return nil, err
	}
	return &data, nil
}

func bytesToKB(v int64) int64 {
	if v <= 0 {
		return 0
	}
	return v / 1024
}

func (q *QBEngine) Session(ctx context.Context) (*SessionInfo, error) {
	version, err := q.Version(ctx)
	if err != nil {
		return nil, err
	}
	prefs, err := q.preferences(ctx)
	if err != nil {
		return nil, err
	}
	data, err := q.mainData(ctx)
	if err != nil {
		return nil, err
	}
	return &SessionInfo{
		Version:               version,
		DownloadDir:           prefs.SavePath,
		SpeedLimitDown:        bytesToKB(prefs.DlLimit),
		SpeedLimitDownEnabled: prefs.DlLimit > 0,
		SpeedLimitUp:          bytesToKB(prefs.UpLimit),
		SpeedLimitUpEnabled:   prefs.UpLimit > 0,
		AltSpeedDown:          bytesToKB(prefs.AltDlLimit),
		AltSpeedUp:            bytesToKB(prefs.AltUpLimit),
		AltSpeedEnabled:       data.ServerState.UseAltSpeedLimits,
		PeerPort:              prefs.ListenPort,
		PeerPortRandomOnStart: prefs.RandomPort,
		DHTEnabled:            prefs.DHT,
		PortForwardingEnabled: prefs.UPnP,
		LPDEnabled:            prefs.LSD,
		DownloadQueueEnabled:  prefs.QueueingEnabled,
		DownloadQueueSize:     prefs.MaxActiveDownloads,
		SeedQueueEnabled:      prefs.QueueingEnabled,
		SeedQueueSize:         prefs.MaxActiveUploads,
		StartAddedTorrents:    !prefs.AddStoppedEnabled,
		RenamePartialFiles:    !prefs.IncompleteFilesExt,
		IncompleteDirEnabled:  prefs.TempPathEnabled,
		IncompleteDir:         prefs.TempPath,
	}, nil
}

func (q *QBEngine) Stats(ctx context.Context) (*SessionStats, error) {
	data, err := q.mainData(ctx)
	if err != nil {
		return nil, err
	}
	state := data.ServerState
	return &SessionStats{
		DownloadSpeed: state.DlInfoSpeed,
		UploadSpeed:   state.UpInfoSpeed,
		CumulativeStats: StatsFields{
			DownloadedBytes: state.AlltimeDL,
			UploadedBytes:   state.AlltimeUL,
		},
		CurrentStats: StatsFields{
			DownloadedBytes: state.DlInfoData,
			UploadedBytes:   state.UpInfoData,
		},
	}, nil
}

type qbRawTorrent struct {
	Hash         string  `json:"hash"`
	InfohashV1   string  `json:"infohash_v1"`
	InfohashV2   string  `json:"infohash_v2"`
	Name         string  `json:"name"`
	State        string  `json:"state"`
	Progress     float64 `json:"progress"`
	Size         int64   `json:"size"`
	TotalSize    int64   `json:"total_size"`
	AmountLeft   int64   `json:"amount_left"`
	DlSpeed      int64   `json:"dlspeed"`
	UpSpeed      int64   `json:"upspeed"`
	Ratio        float64 `json:"ratio"`
	Eta          int64   `json:"eta"`
	NumSeeds     int     `json:"num_seeds"`
	NumLeechs    int     `json:"num_leechs"`
	AddedOn      int64   `json:"added_on"`
	LastActivity int64   `json:"last_activity"`
	CompletionOn int64   `json:"completion_on"`
	SavePath     string  `json:"save_path"`
	Downloaded   int64   `json:"downloaded"`
	Uploaded     int64   `json:"uploaded"`
	Category     string  `json:"category"`
	Tags         string  `json:"tags"`
	DownloadPath string  `json:"download_path"`
	AutoTMM      bool    `json:"auto_tmm"`
	Sequential   bool    `json:"seq_dl"`
	ForceStart   bool    `json:"force_start"`
	Availability float64 `json:"availability"`
}

func (r qbRawTorrent) id() string {
	if r.Hash != "" {
		return r.Hash
	}
	if r.InfohashV1 != "" {
		return r.InfohashV1
	}
	return r.InfohashV2
}

// normalizeQBState maps qBittorrent 5.x state names onto the numeric status
// values the existing admin UI renders. It also returns the error fields.
func normalizeQBState(state string) (status int, errCode int, errText string, stalled bool) {
	switch state {
	case "error":
		return 0, 1, "任务发生错误", false
	case "missingFiles":
		return 0, 2, "文件丢失，请检查下载目录", false
	case "stoppedDL", "stoppedUP", "pausedDL", "pausedUP":
		return 0, 0, "", false
	case "checkingDL", "checkingUP", "checkingResumeData":
		return 2, 0, "", false
	case "queuedDL":
		return 3, 0, "", false
	case "queuedUP":
		return 5, 0, "", false
	case "uploading", "forcedUP":
		return 6, 0, "", false
	case "stalledUP":
		return 6, 0, "", true
	case "stalledDL":
		return 4, 0, "", true
	case "downloading", "forcedDL", "metaDL", "forcedMetaDL", "allocating", "moving":
		return 4, 0, "", false
	default:
		return 0, 0, "", false
	}
}

func normalizeQBTorrent(raw qbRawTorrent) Torrent {
	status, errCode, errText, stalled := normalizeQBState(raw.State)
	name := raw.Name
	if name == "" {
		name = raw.id()
	}
	id := raw.id()
	return Torrent{
		ID:                 id,
		HashString:         id,
		Name:               name,
		Status:             status,
		TotalSize:          raw.TotalSize,
		SizeWhenDone:       raw.Size,
		LeftUntilDone:      raw.AmountLeft,
		PercentDone:        raw.Progress,
		RateDownload:       raw.DlSpeed,
		RateUpload:         raw.UpSpeed,
		UploadRatio:        raw.Ratio,
		ETA:                raw.Eta,
		PeersConnected:     raw.NumSeeds + raw.NumLeechs,
		PeersSendingToUs:   raw.NumSeeds,
		PeersGettingFromUs: raw.NumLeechs,
		DownloadedEver:     raw.Downloaded,
		UploadedEver:       raw.Uploaded,
		AddedDate:          raw.AddedOn,
		ActivityDate:       raw.LastActivity,
		DoneDate:           raw.CompletionOn,
		DownloadDir:        raw.SavePath,
		Error:              errCode,
		ErrorString:        errText,
		IsFinished:         raw.Progress >= 1,
		IsStalled:          stalled,
	}
}

func (q *QBEngine) rawTorrents(ctx context.Context, hashes []string) ([]qbRawTorrent, error) {
	var query url.Values
	if len(hashes) > 0 {
		query = url.Values{"hashes": {strings.Join(hashes, "|")}}
	}
	var raw []qbRawTorrent
	data, err := q.get(ctx, "/torrents/info", query)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("decode qBittorrent torrent list: %w", err)
	}
	return raw, nil
}

func (q *QBEngine) Torrents(ctx context.Context) ([]Torrent, error) {
	raw, err := q.rawTorrents(ctx, nil)
	if err != nil {
		return nil, err
	}
	out := make([]Torrent, 0, len(raw))
	for _, item := range raw {
		out = append(out, normalizeQBTorrent(item))
	}
	return out, nil
}

func normalizePath(p string) string {
	if len(p) > 1 {
		p = strings.TrimRight(p, "/")
	}
	return p
}

func (q *QBEngine) SetDownloadDir(ctx context.Context, target string) error {
	payload, err := json.Marshal(map[string]any{"save_path": target})
	if err != nil {
		return err
	}
	if _, err := q.postForm(ctx, "/app/setPreferences", url.Values{"json": {string(payload)}}); err != nil {
		return err
	}
	prefs, err := q.preferences(ctx)
	if err != nil {
		return err
	}
	if normalizePath(prefs.SavePath) != normalizePath(target) {
		return fmt.Errorf("qBittorrent save_path readback mismatch: got %q want %q", prefs.SavePath, target)
	}
	return nil
}

func sameLimit(got, want int64) bool { return got == want }

func (q *QBEngine) SetSpeedLimits(ctx context.Context, update speedSettingsRequest) error {
	prefs, err := q.preferences(ctx)
	if err != nil {
		return err
	}
	changes := map[string]int64{}
	if update.SpeedLimitDown != nil || update.SpeedLimitDownEnabled != nil {
		limit := prefs.DlLimit
		if update.SpeedLimitDown != nil {
			limit = *update.SpeedLimitDown * 1024
		}
		if update.SpeedLimitDownEnabled != nil && !*update.SpeedLimitDownEnabled {
			limit = 0
		}
		changes["dl_limit"] = limit
	}
	if update.SpeedLimitUp != nil || update.SpeedLimitUpEnabled != nil {
		limit := prefs.UpLimit
		if update.SpeedLimitUp != nil {
			limit = *update.SpeedLimitUp * 1024
		}
		if update.SpeedLimitUpEnabled != nil && !*update.SpeedLimitUpEnabled {
			limit = 0
		}
		changes["up_limit"] = limit
	}
	if update.AltSpeedDown != nil {
		changes["alt_dl_limit"] = *update.AltSpeedDown * 1024
	}
	if update.AltSpeedUp != nil {
		changes["alt_up_limit"] = *update.AltSpeedUp * 1024
	}
	if len(changes) > 0 {
		payload, err := json.Marshal(changes)
		if err != nil {
			return err
		}
		if _, err := q.postForm(ctx, "/app/setPreferences", url.Values{"json": {string(payload)}}); err != nil {
			return err
		}
		after, err := q.preferences(ctx)
		if err != nil {
			return err
		}
		for key, want := range changes {
			var got int64
			switch key {
			case "dl_limit":
				got = after.DlLimit
			case "up_limit":
				got = after.UpLimit
			case "alt_dl_limit":
				got = after.AltDlLimit
			case "alt_up_limit":
				got = after.AltUpLimit
			}
			if !sameLimit(got, want) {
				return fmt.Errorf("qBittorrent preference %s readback mismatch: got %d want %d", key, got, want)
			}
		}
	}
	if update.AltSpeedEnabled != nil {
		if err := q.setAltSpeedMode(ctx, *update.AltSpeedEnabled); err != nil {
			return err
		}
	}
	return nil
}

func (q *QBEngine) altSpeedMode(ctx context.Context) (bool, error) {
	data, err := q.get(ctx, "/transfer/speedLimitsMode", nil)
	if err != nil {
		return false, err
	}
	switch strings.TrimSpace(string(data)) {
	case "1", "true", "True":
		return true, nil
	case "0", "false", "False":
		return false, nil
	default:
		return false, fmt.Errorf("unexpected qBittorrent speedLimitsMode value %q", strings.TrimSpace(string(data)))
	}
}

func (q *QBEngine) setAltSpeedMode(ctx context.Context, want bool) error {
	current, err := q.altSpeedMode(ctx)
	if err != nil {
		return err
	}
	if current == want {
		return nil
	}
	mode := "0"
	if want {
		mode = "1"
	}
	_, setErr := q.postForm(ctx, "/transfer/setSpeedLimitsMode", url.Values{"mode": {mode}})
	if setErr != nil {
		// Older qBittorrent builds expose only the toggle endpoint. It is not
		// idempotent, so read the mode first (above) and toggle only on a mismatch.
		var apiErr *QBAPIError
		if !errors.As(setErr, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
			return setErr
		}
		if _, err := q.postForm(ctx, "/transfer/toggleSpeedLimitsMode", nil); err != nil {
			return err
		}
	}
	after, err := q.altSpeedMode(ctx)
	if err != nil {
		return err
	}
	if after != want {
		return fmt.Errorf("qBittorrent alternate speed mode readback mismatch: got %v want %v", after, want)
	}
	return nil
}

// bencodeEnd returns the offset just past the bencoded value starting at pos.
func bencodeEnd(data []byte, pos int, depth int) (int, bool) {
	if depth > 64 || pos < 0 || pos >= len(data) {
		return 0, false
	}
	switch data[pos] {
	case 'i':
		end := bytes.IndexByte(data[pos+1:], 'e')
		if end < 0 {
			return 0, false
		}
		return pos + 1 + end + 1, true
	case 'l', 'd':
		pos++
		for pos < len(data) && data[pos] != 'e' {
			next, ok := bencodeEnd(data, pos, depth+1)
			if !ok {
				return 0, false
			}
			pos = next
		}
		if pos >= len(data) {
			return 0, false
		}
		return pos + 1, true
	default:
		if data[pos] < '0' || data[pos] > '9' {
			return 0, false
		}
		colon := bytes.IndexByte(data[pos:], ':')
		if colon <= 0 || colon > 10 {
			return 0, false
		}
		length, err := strconv.Atoi(string(data[pos : pos+colon]))
		if err != nil || length < 0 {
			return 0, false
		}
		end := pos + colon + 1 + length
		if end < pos || end > len(data) {
			return 0, false
		}
		return end, true
	}
}

// torrentInfoHash extracts the SHA-1 v1 info-hash from a .torrent payload.
func torrentInfoHash(data []byte) string {
	if len(data) == 0 || data[0] != 'd' {
		return ""
	}
	pos := 1
	for pos < len(data) && data[pos] != 'e' {
		if data[pos] < '0' || data[pos] > '9' {
			return ""
		}
		keyEnd, ok := bencodeEnd(data, pos, 0)
		if !ok {
			return ""
		}
		colon := bytes.IndexByte(data[pos:keyEnd], ':')
		if colon < 0 {
			return ""
		}
		key := string(data[pos+colon+1 : keyEnd])
		valueEnd, ok := bencodeEnd(data, keyEnd, 0)
		if !ok {
			return ""
		}
		if key == "info" {
			sum := sha1.Sum(data[keyEnd:valueEnd])
			return hex.EncodeToString(sum[:])
		}
		pos = valueEnd
	}
	return ""
}

// magnetInfoHash extracts a BitTorrent v1 info-hash from a magnet URI.
func magnetInfoHash(source string) string {
	parsed, err := url.Parse(strings.TrimSpace(source))
	if err != nil || !strings.EqualFold(parsed.Scheme, "magnet") {
		return ""
	}
	for _, xt := range parsed.Query()["xt"] {
		if len(xt) < 9 || !strings.EqualFold(xt[:9], "urn:btih:") {
			continue
		}
		value := xt[9:]
		if len(value) == 40 {
			if raw, err := hex.DecodeString(value); err == nil && len(raw) == 20 {
				return strings.ToLower(value)
			}
		}
		if len(value) == 32 {
			if raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(value)); err == nil && len(raw) == 20 {
				return hex.EncodeToString(raw)
			}
		}
	}
	return ""
}

func magnetDisplayName(source string) string {
	parsed, err := url.Parse(strings.TrimSpace(source))
	if err == nil {
		if name := strings.TrimSpace(parsed.Query().Get("dn")); name != "" {
			return name
		}
	}
	return "磁力任务"
}

func (q *QBEngine) findTorrentRef(ctx context.Context, hash, fallbackName string) torrentRef {
	hash = strings.ToLower(strings.TrimSpace(hash))
	if hash != "" {
		for attempt := 0; attempt < 6; attempt++ {
			raw, err := q.rawTorrents(ctx, []string{hash})
			if err == nil {
				for _, item := range raw {
					if strings.EqualFold(item.id(), hash) || strings.EqualFold(item.InfohashV1, hash) || strings.EqualFold(item.InfohashV2, hash) {
						name := item.Name
						if name == "" {
							name = fallbackName
						}
						return torrentRef{ID: hash, Name: name, HashString: hash}
					}
				}
			}
			select {
			case <-ctx.Done():
				return torrentRef{ID: hash, Name: fallbackName, HashString: hash}
			case <-time.After(150 * time.Millisecond):
			}
		}
	}
	return torrentRef{ID: hash, Name: fallbackName, HashString: hash}
}

// findNewTorrentRef resolves an HTTP(S) .torrent URL that qBittorrent accepted
// asynchronously. The add response carries no id in that case, so compare the
// post-add list with the snapshot taken immediately before submitting it.
func (q *QBEngine) findNewTorrentRef(ctx context.Context, before map[string]struct{}, fallbackName string) torrentRef {
	for attempt := 0; attempt < 12; attempt++ {
		raw, err := q.rawTorrents(ctx, nil)
		if err == nil {
			for _, item := range raw {
				id := strings.ToLower(item.id())
				if id == "" {
					continue
				}
				if _, existed := before[id]; existed {
					continue
				}
				name := item.Name
				if name == "" {
					name = fallbackName
				}
				return torrentRef{ID: id, Name: name, HashString: id}
			}
		}
		select {
		case <-ctx.Done():
			return torrentRef{Name: fallbackName}
		case <-time.After(200 * time.Millisecond):
		}
	}
	return torrentRef{Name: fallbackName}
}

func (q *QBEngine) postMultipartAdd(ctx context.Context, fields map[string]string, fileName string, fileData []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			return nil, err
		}
	}
	if fileData != nil {
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="torrents"; filename="%s"`, strings.ReplaceAll(fileName, `"`, `_`)))
		header.Set("Content-Type", "application/x-bittorrent")
		part, err := writer.CreatePart(header)
		if err != nil {
			return nil, err
		}
		if _, err := part.Write(fileData); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return q.do(ctx, http.MethodPost, "/torrents/add", &buf, writer.FormDataContentType())
}

type qbAddResponse struct {
	AddedTorrentIDs []string `json:"added_torrent_ids"`
	FailureCount    int      `json:"failure_count"`
	PendingCount    int      `json:"pending_count"`
	SuccessCount    int      `json:"success_count"`
}

func (q *QBEngine) AddTorrent(ctx context.Context, req engineAddRequest) (*engineAddResult, error) {
	fields := map[string]string{"stopped": strconv.FormatBool(req.Paused)}
	if req.DownloadDir != "" {
		fields["savepath"] = req.DownloadDir
	}
	fallbackName := "新任务"
	var candidateHash string
	var fileData []byte
	var beforeIDs map[string]struct{}
	fileName := "upload.torrent"
	if req.Metainfo != nil {
		fileData = req.Metainfo
		candidateHash = torrentInfoHash(req.Metainfo)
		if strings.TrimSpace(req.FileName) != "" {
			fileName = req.FileName
			fallbackName = req.FileName
		}
	} else {
		fields["urls"] = req.Source
		candidateHash = magnetInfoHash(req.Source)
		if candidateHash == "" {
			if parsed, err := url.Parse(req.Source); err == nil && parsed.Host != "" {
				fallbackName = parsed.Host
			}
			if existing, err := q.rawTorrents(ctx, nil); err == nil {
				beforeIDs = make(map[string]struct{}, len(existing))
				for _, item := range existing {
					beforeIDs[strings.ToLower(item.id())] = struct{}{}
				}
			}
		} else {
			fallbackName = magnetDisplayName(req.Source)
		}
	}
	body, err := q.postMultipartAdd(ctx, fields, fileName, fileData)
	if err != nil {
		var apiErr *QBAPIError
		if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict {
			ref := q.findTorrentRef(ctx, candidateHash, fallbackName)
			return &engineAddResult{Status: "duplicate", Torrent: ref}, nil
		}
		return nil, err
	}
	trimmed := bytes.TrimSpace(body)
	var parsed qbAddResponse
	if len(trimmed) > 0 && trimmed[0] == '{' {
		if err := json.Unmarshal(trimmed, &parsed); err != nil {
			return nil, fmt.Errorf("decode qBittorrent add response: %w", err)
		}
		if parsed.SuccessCount == 0 && parsed.PendingCount == 0 && parsed.FailureCount == 0 {
			return nil, errors.New("qBittorrent reported no added, pending or failed torrents")
		}
		if parsed.SuccessCount == 0 && parsed.PendingCount == 0 {
			return nil, fmt.Errorf("qBittorrent rejected the torrent (failures=%d)", parsed.FailureCount)
		}
		hash := candidateHash
		if len(parsed.AddedTorrentIDs) > 0 {
			hash = parsed.AddedTorrentIDs[0]
		}
		var ref torrentRef
		if hash == "" && beforeIDs != nil {
			ref = q.findNewTorrentRef(ctx, beforeIDs, fallbackName)
		} else {
			ref = q.findTorrentRef(ctx, hash, fallbackName)
		}
		return &engineAddResult{Status: "added", Torrent: ref}, nil
	}
	if bytes.EqualFold(trimmed, []byte("Ok.")) {
		var ref torrentRef
		if candidateHash == "" && beforeIDs != nil {
			ref = q.findNewTorrentRef(ctx, beforeIDs, fallbackName)
		} else {
			ref = q.findTorrentRef(ctx, candidateHash, fallbackName)
		}
		return &engineAddResult{Status: "added", Torrent: ref}, nil
	}
	return nil, fmt.Errorf("unexpected qBittorrent add response: %q", string(trimmed))
}

func (q *QBEngine) TorrentAction(ctx context.Context, ids []string, action string) error {
	if len(ids) == 0 {
		return errors.New("no torrent ids supplied")
	}
	for _, id := range ids {
		if !validTorrentID(id) {
			return fmt.Errorf("invalid torrent id %q", id)
		}
	}
	hashes := strings.Join(ids, "|")
	var err error
	switch action {
	case "start":
		_, err = q.postForm(ctx, "/torrents/start", url.Values{"hashes": {hashes}})
	case "stop":
		_, err = q.postForm(ctx, "/torrents/stop", url.Values{"hashes": {hashes}})
	case "verify":
		_, err = q.postForm(ctx, "/torrents/recheck", url.Values{"hashes": {hashes}})
	case "reannounce":
		_, err = q.postForm(ctx, "/torrents/reannounce", url.Values{"hashes": {hashes}})
	case "remove":
		_, err = q.postForm(ctx, "/torrents/delete", url.Values{"hashes": {hashes}, "deleteFiles": {"false"}})
	case "remove-data":
		_, err = q.postForm(ctx, "/torrents/delete", url.Values{"hashes": {hashes}, "deleteFiles": {"true"}})
	default:
		return fmt.Errorf("unsupported torrent action %q", action)
	}
	return err
}

// validTorrentID accepts the 40-char v1 or 64-char v2 hexadecimal info-hash
// that qBittorrent uses as a task identifier.
func validTorrentID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func (q *QBEngine) FreeSpace(ctx context.Context, path string) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return freeSpaceBytes(path)
}
