package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const defaultTrimSocket = "/var/run/trim_open_gateway_apiscope.socket"

// TrimClient calls only the documented fnOS backend APIs over the gateway's
// Unix socket. The bearer token is read from TRIM_API_TOKEN on every call and
// is never cached, logged, persisted, or sent to the browser.
type TrimClient struct {
	client  *http.Client
	appName string
}

func newTrimClient(appName string) *TrimClient {
	socket := os.Getenv("TRIM_API_SOCKET")
	if socket == "" {
		socket = defaultTrimSocket
	}
	return &TrimClient{
		appName: appName,
		client: &http.Client{
			Timeout: 8 * time.Second,
			Transport: &http.Transport{
				DisableKeepAlives: true,
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					d := net.Dialer{Timeout: 2 * time.Second}
					return d.DialContext(ctx, "unix", socket)
				},
			},
		},
	}
}

type trimEnvelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func (t *TrimClient) call(ctx context.Context, reqName string, data any, out any) error {
	token := os.Getenv("TRIM_API_TOKEN")
	if token == "" {
		return errors.New("应用未获得飞牛开放 API 令牌（TRIM_API_TOKEN 为空）")
	}
	if data == nil {
		data = map[string]any{}
	}
	payload, err := json.Marshal(map[string]any{
		"reqId":   strconv.FormatInt(time.Now().UnixNano(), 10),
		"req":     reqName,
		"appName": t.appName,
		"data":    data,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/api/v1/trimapp", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("飞牛开放 API 无法连接: %w", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	resp.Body.Close()
	if readErr != nil {
		return fmt.Errorf("读取飞牛开放 API 响应失败: %w", readErr)
	}
	var env trimEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("飞牛开放 API 返回 HTTP %d", resp.StatusCode)
		}
		return errors.New("飞牛开放 API 返回了无法解析的响应")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("飞牛开放 API 返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(env.Msg))
	}
	if env.Code != 0 {
		return fmt.Errorf("飞牛开放 API 错误（%d）: %s", env.Code, strings.TrimSpace(env.Msg))
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("解析飞牛开放 API 数据失败: %w", err)
		}
	}
	return nil
}

func decodeStringArray(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return []string{}, nil
	}
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil {
		if arr == nil {
			arr = []string{}
		}
		return arr, nil
	}
	var obj struct {
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		if obj.Paths == nil {
			obj.Paths = []string{}
		}
		return obj.Paths, nil
	}
	return nil, errors.New("无法解析目录授权列表")
}

// SharedFolders returns directories an administrator has explicitly shared
// with this app. Application-shared access is intentional: transmission-daemon
// has one global default download directory, not one per fnOS user.
func (t *TrimClient) SharedFolders(ctx context.Context) ([]string, error) {
	var raw json.RawMessage
	if err := t.call(ctx, "trim.file.getSharedAccessibleFolders", map[string]any{}, &raw); err != nil {
		return nil, err
	}
	return decodeStringArray(raw)
}

type ConvertedPath struct {
	Path         string `json:"path"`
	SemanticPath string `json:"semanticPath"`
}

// ConvertPaths follows both response shapes seen on fnOS: the documented
// {status,result:[...]} wrapper and some hosts return the raw item array.
func (t *TrimClient) ConvertPaths(ctx context.Context, paths []string, language string) (map[string]string, error) {
	out := make(map[string]string, len(paths))
	if len(paths) == 0 {
		return out, nil
	}
	if language == "" {
		language = "zh-CN"
	}
	var raw json.RawMessage
	if err := t.call(ctx, "trim.file.convertPath", map[string]any{
		"path":     paths,
		"language": language,
	}, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	items, err := parseConverted(raw)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.Path != "" && item.SemanticPath != "" {
			out[item.Path] = item.SemanticPath
		}
	}
	return out, nil
}

func parseConverted(raw json.RawMessage) ([]ConvertedPath, error) {
	var items []ConvertedPath
	if err := json.Unmarshal(raw, &items); err == nil {
		return items, nil
	}
	var wrapped struct {
		Status int             `json:"status"`
		Result []ConvertedPath `json:"result"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, errors.New("无法解析路径转换结果")
	}
	if wrapped.Status != 0 {
		return nil, fmt.Errorf("路径转换失败（status %d）", wrapped.Status)
	}
	return wrapped.Result, nil
}

type UserACL struct {
	Path      string `json:"path"`
	Readable  bool   `json:"readable"`
	Writable  bool   `json:"writable"`
	Deletable bool   `json:"deletable"`
}

func (t *TrimClient) CheckUserACL(ctx context.Context, uid int64, path string) (*UserACL, error) {
	var raw json.RawMessage
	if err := t.call(ctx, "trim.file.checkUserACL", map[string]any{
		"uid":  uid,
		"path": path,
	}, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, errors.New("飞牛权限检查未返回结果")
	}
	var items []UserACL
	if err := json.Unmarshal(raw, &items); err != nil {
		var single UserACL
		if err2 := json.Unmarshal(raw, &single); err2 != nil {
			return nil, errors.New("无法解析飞牛权限检查结果")
		}
		items = []UserACL{single}
	}
	if len(items) == 0 {
		return nil, errors.New("飞牛权限检查未返回该目录")
	}
	for i := range items {
		if items[i].Path == path {
			return &items[i], nil
		}
	}
	return &items[0], nil
}
