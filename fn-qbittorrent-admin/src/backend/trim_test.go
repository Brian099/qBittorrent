package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestDecodeStringArray(t *testing.T) {
	cases := map[string][]string{
		`["/vol1/a","/vol2/b"]`: {"/vol1/a", "/vol2/b"},
		`{"paths":["/vol1/a"]}`: {"/vol1/a"},
		`null`:                  {},
	}
	for raw, want := range cases {
		got, err := decodeStringArray([]byte(raw))
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: got %v want %v", raw, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: got %v want %v", raw, got, want)
			}
		}
	}
}

func TestParseConvertedAcceptsDocumentedAndLiveShapes(t *testing.T) {
	shapes := []string{
		`[{"path":"/vol1/a","semanticPath":"存储空间1/文件/a"}]`,
		`{"status":0,"result":[{"path":"/vol1/a","semanticPath":"存储空间1/文件/a"}]}`,
	}
	for _, raw := range shapes {
		items, err := parseConverted(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if len(items) != 1 || items[0].Path != "/vol1/a" || items[0].SemanticPath != "存储空间1/文件/a" {
			t.Fatalf("%s: unexpected items %+v", raw, items)
		}
	}
	if _, err := parseConverted(json.RawMessage(`{"status":1,"result":[]}`)); err == nil {
		t.Fatal("non-zero conversion status should be an error")
	}
}

func TestTrimEnvelopeDecode(t *testing.T) {
	// Guard the helper used by TrimClient.call so a code!=0 response cannot be
	// mistaken for a successful empty data response.
	var env trimEnvelope
	payload := []byte(`{"code":1000002,"msg":"管理员权限或 API Scope 不足","data":null}`)
	if err := json.Unmarshal(payload, &env); err != nil {
		t.Fatal(err)
	}
	if env.Code == 0 || !bytes.Contains([]byte(env.Msg), []byte("Scope")) {
		t.Fatalf("unexpected envelope %+v", env)
	}
}
