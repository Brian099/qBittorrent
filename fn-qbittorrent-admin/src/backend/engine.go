package main

import "context"

// Engine is the download-engine boundary used by the gateway. The HTTP API
// and browser UI consume normalized views from this interface; engine-specific
// protocols, states and units stay in the implementation.
type Engine interface {
	Version(ctx context.Context) (string, error)
	Session(ctx context.Context) (*SessionInfo, error)
	Stats(ctx context.Context) (*SessionStats, error)
	Torrents(ctx context.Context) ([]Torrent, error)
	SetDownloadDir(ctx context.Context, target string) error
	SetSpeedLimits(ctx context.Context, update speedSettingsRequest) error
	AddTorrent(ctx context.Context, req engineAddRequest) (*engineAddResult, error)
	TorrentAction(ctx context.Context, ids []string, action string) error
	FreeSpace(ctx context.Context, path string) (int64, error)
}

// engineAddRequest carries already validated input. Metainfo is the decoded
// .torrent file; Source is a magnet/HTTP(S) URL. Exactly one is set.
type engineAddRequest struct {
	Source      string
	Metainfo    []byte
	FileName    string
	DownloadDir string
	Paused      bool
}

type engineAddResult struct {
	Status  string // "added" or "duplicate"
	Torrent torrentRef
}

// SessionInfo is the normalized session view consumed by stateResponse.
type SessionInfo struct {
	Version               string
	DownloadDir           string
	SpeedLimitDown        int64 // KB/s, 0 means unlimited
	SpeedLimitDownEnabled bool
	SpeedLimitUp          int64 // KB/s
	SpeedLimitUpEnabled   bool
	AltSpeedDown          int64 // KB/s
	AltSpeedUp            int64 // KB/s
	AltSpeedEnabled       bool
	PeerPort              int
	PeerPortRandomOnStart bool
	DHTEnabled            bool
	PortForwardingEnabled bool
	LPDEnabled            bool
	DownloadQueueEnabled  bool
	DownloadQueueSize     int
	SeedQueueEnabled      bool
	SeedQueueSize         int
	StartAddedTorrents    bool
	RenamePartialFiles    bool
	IncompleteDirEnabled  bool
	IncompleteDir         string
}

type StatsFields struct {
	DownloadedBytes int64 `json:"downloadedBytes"`
	UploadedBytes   int64 `json:"uploadedBytes"`
	FilesAdded      int64 `json:"filesAdded"`
	SessionCount    int64 `json:"sessionCount"`
	SecondsActive   int64 `json:"secondsActive"`
}

type SessionStats struct {
	ActiveTorrentCount int         `json:"activeTorrentCount"`
	DownloadSpeed      int64       `json:"downloadSpeed"`
	UploadSpeed        int64       `json:"uploadSpeed"`
	PausedTorrentCount int         `json:"pausedTorrentCount"`
	TorrentCount       int         `json:"torrentCount"`
	CumulativeStats    StatsFields `json:"cumulative-stats"`
	CurrentStats       StatsFields `json:"current-stats"`
}

// Torrent is the normalized task view. ID is an opaque info-hash string.
// Status keeps the numeric values the existing browser UI renders:
//
//	0 stopped/paused, 1 waiting, 2 checking, 3 queued download,
//	4 downloading, 5 queued upload, 6 uploading
type Torrent struct {
	ID                 string  `json:"id"`
	HashString         string  `json:"hashString"`
	Name               string  `json:"name"`
	Status             int     `json:"status"`
	TotalSize          int64   `json:"totalSize"`
	SizeWhenDone       int64   `json:"sizeWhenDone"`
	LeftUntilDone      int64   `json:"leftUntilDone"`
	PercentDone        float64 `json:"percentDone"`
	RateDownload       int64   `json:"rateDownload"`
	RateUpload         int64   `json:"rateUpload"`
	UploadRatio        float64 `json:"uploadRatio"`
	ETA                int64   `json:"eta"`
	PeersConnected     int     `json:"peersConnected"`
	PeersSendingToUs   int     `json:"peersSendingToUs"`
	PeersGettingFromUs int     `json:"peersGettingFromUs"`
	DownloadedEver     int64   `json:"downloadedEver"`
	UploadedEver       int64   `json:"uploadedEver"`
	AddedDate          int64   `json:"addedDate"`
	ActivityDate       int64   `json:"activityDate"`
	DoneDate           int64   `json:"doneDate"`
	DownloadDir        string  `json:"downloadDir"`
	Error              int     `json:"error"`
	ErrorString        string  `json:"errorString"`
	QueuePosition      int     `json:"queuePosition"`
	IsFinished         bool    `json:"isFinished"`
	IsStalled          bool    `json:"isStalled"`
}
