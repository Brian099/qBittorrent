package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func qbConfigPath(profile string) string {
	return filepath.Join(profile, "qBittorrent", "config", "qBittorrent.conf")
}

func TestInitConfigCreatesSafeFreshProfile(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "qb")
	downloads := filepath.Join(dir, "downloads")
	if err := runInitConfig([]string{"--profile", profile, "--downloads", downloads, "--webui-port", "19090", "--peer-port", "51416"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(qbConfigPath(profile))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"[BitTorrent]\n",
		"Session\\DefaultSavePath=" + downloads + "\n",
		"Session\\Port=51416\n",
		"[LegalNotice]\nAccepted=true\n",
		"[WebUI]\nAddress=127.0.0.1\nPort=19090\nLocalHostAuth=false\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("fresh config missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Username=") || strings.Contains(text, "Password") {
		t.Fatalf("fresh config must not create qBittorrent credentials:\n%s", text)
	}
	if info, err := os.Stat(downloads); err != nil || !info.IsDir() {
		t.Fatalf("managed downloads directory was not created: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(qbConfigPath(profile))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("config permissions should be 0600: %v %v", info.Mode().Perm(), err)
		}
	}
}

func TestInitConfigUpdatesExistingProfilePreservingPrefs(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "qb")
	path := qbConfigPath(profile)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	original := "[BitTorrent]\r\nSession\\DefaultSavePath=/vol1/1000/下载\r\nSession\\Port=51416\r\nSession\\QueueingSystemEnabled=false\r\n\r\n[LegalNotice]\r\nAccepted=false\r\n\r\n[WebUI]\r\nAddress=0.0.0.0\r\nPort=8080\r\nLocalHostAuth=true\r\nUsername=admin\r\nPassword_PBKDF2=@ByteArray(secret)\r\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"--profile", profile, "--downloads", filepath.Join(dir, "downloads"), "--webui-port", "19091", "--peer-port", "51417"}
	if err := runInitConfig(args); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	first := string(data)
	for _, want := range []string{
		"Session\\DefaultSavePath=/vol1/1000/下载",
		"Session\\Port=51417",
		"Session\\QueueingSystemEnabled=false",
		"Accepted=true",
		"Address=127.0.0.1",
		"Port=19091",
		"LocalHostAuth=false",
		"Username=admin",
		"Password_PBKDF2=@ByteArray(secret)",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("updated config missing %q:\n%s", want, first)
		}
	}
	for _, bad := range []string{"Address=0.0.0.0", "Port=8080", "LocalHostAuth=true", "Accepted=false", "Session\\Port=51416"} {
		if strings.Contains(first, bad) {
			t.Fatalf("stale setting %q survived:\n%s", bad, first)
		}
	}
	if strings.Contains(first, "\r") {
		t.Fatalf("updater left CRLF line endings")
	}
	// A second launch must be stable and must not reset the user's save path.
	if err := runInitConfig(args); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(path)
	if string(second) != first {
		t.Fatalf("init-config is not idempotent:\n--- first ---\n%s\n--- second ---\n%s", first, second)
	}
}

func TestInitConfigRejectsUnsafeOrMissingArguments(t *testing.T) {
	dir := t.TempDir()
	base := []string{"--profile", filepath.Join(dir, "qb"), "--downloads", filepath.Join(dir, "downloads")}
	cases := map[string][]string{
		"missing profile":   {},
		"missing downloads": {"--profile", filepath.Join(dir, "qb")},
		"wildcard bind":     append(append([]string{}, base...), "--webui-port", "19090", "--peer-port", "51416", "--webui-address", "0.0.0.0"),
		"zero webui port":   append(append([]string{}, base...), "--webui-port", "0", "--peer-port", "51416"),
		"high peer port":    append(append([]string{}, base...), "--webui-port", "19090", "--peer-port", "70000"),
		"same ports":        append(append([]string{}, base...), "--webui-port", "19090", "--peer-port", "19090"),
	}
	for name, args := range cases {
		if err := runInitConfig(args); err == nil {
			t.Fatalf("%s: expected error", name)
		}
	}
	if _, err := os.Stat(qbConfigPath(filepath.Join(dir, "qb"))); !os.IsNotExist(err) {
		t.Fatalf("invalid arguments must not create a config: %v", err)
	}
}

func TestInitConfigBacksUpInvalidProfile(t *testing.T) {
	dir := t.TempDir()
	profile := filepath.Join(dir, "qb")
	path := qbConfigPath(profile)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte{0xff, 0x00, 0xfe, 'x'}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runInitConfig([]string{"--profile", profile, "--downloads", filepath.Join(dir, "downloads")}); err != nil {
		t.Fatal(err)
	}
	backups, _ := filepath.Glob(path + ".corrupt-*")
	if len(backups) != 1 {
		t.Fatalf("expected one backup of corrupt profile, got %v", backups)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "LocalHostAuth=false") {
		t.Fatalf("fresh profile was not written after invalid one:\n%s", data)
	}
}

func TestUpsertINIValuePreservesUnrelatedContent(t *testing.T) {
	base := "[Other]\nFoo=bar\n\n[WebUI]\nUsername=admin\n\n[Z]\nQ=1\n"
	got := upsertINIValue(base, "WebUI", "Address", "127.0.0.1")
	got = upsertINIValue(got, "WebUI", "Username", "brian")
	got = upsertINIValue(got, "Missing", "K", "V")
	got = upsertINIValue(got, "WebUI", "Address", "127.0.0.1")
	for _, want := range []string{"[Other]\nFoo=bar\n", "[WebUI]\nUsername=brian\nAddress=127.0.0.1\n", "[Z]\nQ=1\n", "[Missing]\nK=V\n"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing block %q in:\n%s", want, got)
		}
	}
	if strings.Count(got, "Address=") != 1 || strings.Count(got, "Username=") != 1 || strings.Count(got, "K=V") != 1 {
		t.Fatalf("duplicate keys were inserted:\n%s", got)
	}
}
