package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/version"
)

// APIError 是服务器返回的错误。
type APIError struct {
	Status  int
	Code    string
	Message string
	Extra   map[string]any
}

func (e *APIError) Error() string { return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Message) }

// netError 表示网络层失败（离线）。
type netError struct{ err error }

func (e *netError) Error() string { return "网络不可用：" + e.err.Error() }
func (e *netError) Unwrap() error { return e.err }

// IsOffline 判断错误是不是网络不通。
func IsOffline(err error) bool {
	var ne *netError
	return errors.As(err, &ne) || errors.Is(err, ErrOffline)
}

func (s *Syncer) userAgent() string { return "lemon-note-desktop/" + version.Version }

func (s *Syncer) url(path string) string { return strings.TrimRight(s.cfg.BaseURL, "/") + path }

func (s *Syncer) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.url(path), body)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	tok := s.cfg.Token
	conn := s.connID
	s.mu.Unlock()
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("User-Agent", s.userAgent())
	if conn != "" {
		req.Header.Set("X-Lemon-Conn", conn)
	}
	return req, nil
}

func (s *Syncer) do(req *http.Request) (*http.Response, error) {
	resp, err := s.cfg.HTTPClient.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		return nil, &netError{err}
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var e struct {
			Error struct {
				Code    string         `json:"code"`
				Message string         `json:"message"`
				Extra   map[string]any `json:"extra"`
			} `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		ae := &APIError{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message, Extra: e.Error.Extra}
		if resp.StatusCode == 401 {
			return nil, fmt.Errorf("%w: %s", ErrAuth, ae.Message)
		}
		if resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
			return nil, &netError{ae}
		}
		return nil, ae
	}
	return resp, nil
}

// call 发 JSON 请求并解析 JSON 响应。
func (s *Syncer) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := s.newRequest(ctx, method, path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := s.do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	dec := json.NewDecoder(resp.Body)
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return &netError{fmt.Errorf("响应不完整: %w", err)}
	}
	return nil
}

// Call 用设备令牌直接调用服务器接口（核心「直连服务器」的请求也可以用它）。
func (s *Syncer) Call(ctx context.Context, method, path string, in, out any) error {
	return s.call(ctx, method, path, in, out)
}
