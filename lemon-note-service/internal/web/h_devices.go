package web

import (
	"net/http"
	"strings"

	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/auth"
	"github.com/LemonITCN/lemon-note/lemon-note-service/internal/model"
	"github.com/go-chi/chi/v5"
)

// 原生客户端的设备令牌（desktop.md §8.1）：客户端先用账号口令（加两步验证）登录拿到会话，
// 再调用 POST /api/auth/device-token 换一个长期有效的设备令牌，之后用 Bearer 令牌访问全部接口与实时连接。
// 设备令牌 60 天未用过期，每次使用续期；在「设置 → 登录设备」里可见、可撤销。

func (s *Server) handleCreateDeviceToken(w http.ResponseWriter, r *http.Request) error {
	a, err := sessionOnly(r)
	if err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSONLimit(r, &in, 4096); err != nil {
		return err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "Lemon Note"
	}
	raw, t, err := s.Auth.CreateDeviceToken(r.Context(), a.User.ID, name)
	if err != nil {
		return err
	}
	s.audit(r, a.User.ID, "device_token_created", t.ID, map[string]any{"name": t.Name})
	return ok(w, map[string]any{"token": raw, "id": t.ID, "name": t.Name, "expires_at": auth.DeviceExpiresAt(t), "user": viewUser(a.User)})
}

func (s *Server) deviceViews(r *http.Request) ([]map[string]any, error) {
	a := AuthOf(r)
	var list []model.APIToken
	if err := s.Store.Select(r.Context(), &list, "SELECT * FROM api_tokens WHERE user_id = ? AND kind = 'device' AND revoked_at IS NULL ORDER BY created_at DESC", a.User.ID); err != nil {
		return nil, err
	}
	now := model.Now()
	out := make([]map[string]any, 0, len(list))
	for i := range list {
		t := &list[i]
		exp := auth.DeviceExpiresAt(t)
		if exp < now {
			continue
		}
		out = append(out, map[string]any{"id": t.ID, "name": t.Name, "created_at": t.CreatedAt, "last_used_at": t.LastUsedAt,
			"expires_at": exp, "current": a.Token != nil && a.Token.ID == t.ID})
	}
	return out, nil
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) error {
	out, err := s.deviceViews(r)
	if err != nil {
		return err
	}
	return ok(w, map[string]any{"devices": out})
}

func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) error {
	a := AuthOf(r)
	id := chi.URLParam(r, "id")
	var t model.APIToken
	if err := s.Store.Get(r.Context(), &t, "SELECT * FROM api_tokens WHERE id = ? AND user_id = ? AND kind = 'device'", id, a.User.ID); err != nil {
		return errNotFound("设备")
	}
	now := model.Now()
	t.RevokedAt = &now
	if err := s.writePut(r, "api_tokens", &t); err != nil {
		return err
	}
	s.audit(r, a.User.ID, "device_token_revoked", id, map[string]any{"name": t.Name})
	return ok(w, nil)
}
