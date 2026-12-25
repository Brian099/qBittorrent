package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// runInitConfig prepares the official qbittorrent-nox profile before launch.
//
// The security boundary for this application is the fnOS unified gateway and
// the loopback-only qBittorrent WebUI. qBittorrent's own WebUI authentication
// is bypassed only for loopback clients; it is never reachable from the LAN.
// A fresh profile stores downloads in the application-managed fallback
// directory. Existing profiles keep all user preferences, including the
// fnOS-authorized save_path selected through the admin UI. The loopback WebUI
// port and the BitTorrent peer port are always synchronized with the values
// resolved from the install/config wizard, so changing either takes effect on
// the next application start.
func runInitConfig(args []string) error {
	flags := flag.NewFlagSet("init-config", flag.ContinueOnError)
	profile := flags.String("profile", "", "qBittorrent profile directory")
	downloads := flags.String("downloads", "", "initial application-managed download directory")
	webuiPort := flags.Int("webui-port", 19090, "loopback WebUI port")
	peerPort := flags.Int("peer-port", 51416, "BitTorrent peer port")
	webuiAddress := flags.String("webui-address", "127.0.0.1", "loopback WebUI bind address")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*profile) == "" {
		return errors.New("--profile is required")
	}
	if strings.TrimSpace(*downloads) == "" {
		return errors.New("--downloads is required")
	}
	if *webuiAddress != "127.0.0.1" {
		return errors.New("--webui-address must be the loopback address 127.0.0.1")
	}
	if *webuiPort < 1 || *webuiPort > 65535 {
		return errors.New("--webui-port must be between 1 and 65535")
	}
	if *peerPort < 1 || *peerPort > 65535 {
		return errors.New("--peer-port must be between 1 and 65535")
	}
	if *peerPort == *webuiPort {
		return errors.New("--peer-port must differ from --webui-port")
	}
	if err := os.MkdirAll(*downloads, 0o700); err != nil {
		return fmt.Errorf("create managed download directory: %w", err)
	}
	configDir := filepath.Join(*profile, "qBittorrent", "config")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return fmt.Errorf("create qBittorrent config directory: %w", err)
	}
	configPath := filepath.Join(configDir, "qBittorrent.conf")

	fresh := false
	raw, err := os.ReadFile(configPath)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fresh = true
	case err != nil:
		return fmt.Errorf("read qBittorrent.conf: %w", err)
	case len(strings.TrimSpace(string(raw))) == 0:
		fresh = true
	case !utf8.Valid(raw) || strings.ContainsRune(string(raw), '\x00'):
		backup := fmt.Sprintf("%s.corrupt-%d", configPath, time.Now().Unix())
		if renameErr := os.Rename(configPath, backup); renameErr != nil {
			return fmt.Errorf("qBittorrent.conf is not a valid text file and cannot be backed up: %w", renameErr)
		}
		log.Printf("invalid qBittorrent.conf backed up to %s", backup)
		fresh = true
	}

	content := ""
	if fresh {
		content = fmt.Sprintf("[BitTorrent]\nSession\\DefaultSavePath=%s\nSession\\Port=%d\n\n[LegalNotice]\nAccepted=true\n\n[WebUI]\nAddress=127.0.0.1\nPort=%d\nLocalHostAuth=false\n",
			*downloads, *peerPort, *webuiPort)
	} else {
		content = strings.ReplaceAll(string(raw), "\r\n", "\n")
		// These settings are mandatory on every launch: the management server
		// reaches the API only through loopback, and no qBittorrent password is
		// configured for the gateway-fronted deployment.
		updates := []struct {
			section string
			key     string
			value   string
		}{
			{"WebUI", "Address", "127.0.0.1"},
			{"WebUI", "Port", fmt.Sprintf("%d", *webuiPort)},
			{"WebUI", "LocalHostAuth", "false"},
			{"LegalNotice", "Accepted", "true"},
			{"BitTorrent", "Session\\Port", fmt.Sprintf("%d", *peerPort)},
		}
		for _, update := range updates {
			content = upsertINIValue(content, update.section, update.key, update.value)
		}
	}

	if err := writeFileAtomic0600(configPath, []byte(content)); err != nil {
		return fmt.Errorf("write qBittorrent.conf: %w", err)
	}
	return nil
}

func writeFileAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "qbittorrent-conf-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// upsertINIValue changes one key inside one QSettings INI section while
// preserving unrelated sections and values. QSettings keeps nested keys in
// the same section with backslash separators, for example "Session\Port".
func upsertINIValue(content, section, key, value string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	header := "[" + section + "]"
	prefix := key + "="

	sectionStart := -1
	sectionEnd := len(lines)
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if sectionStart >= 0 {
				sectionEnd = i
				break
			}
			if trimmed == header {
				sectionStart = i
			}
		}
	}
	if sectionStart < 0 {
		trimmed := strings.TrimRight(normalized, "\n")
		if trimmed != "" {
			trimmed += "\n\n"
		}
		return trimmed + header + "\n" + prefix + value + "\n"
	}

	insertAt := sectionEnd
	for insertAt > sectionStart+1 && strings.TrimSpace(lines[insertAt-1]) == "" {
		insertAt--
	}
	for i := sectionStart + 1; i < sectionEnd; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, prefix) {
			lines[i] = prefix + value
			out := strings.Join(lines, "\n")
			if !strings.HasSuffix(out, "\n") {
				out += "\n"
			}
			return out
		}
	}
	lines = append(lines, "")
	copy(lines[insertAt+1:], lines[insertAt:])
	lines[insertAt] = prefix + value
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out
}
