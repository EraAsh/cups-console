package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName = "cups_session"
	sessionTTL        = 12 * time.Hour
)

// sessionStore keeps short-lived browser sessions in memory. The API token is
// never sent back to the browser after login: the browser only holds an
// opaque HttpOnly cookie that maps to an expiry time here.
type sessionStore struct {
	mu   sync.Mutex
	data map[string]time.Time
}

func (s *Server) sessionMgr() *sessionStore {
	s.sessOnce.Do(func() {
		s.sessions = &sessionStore{data: map[string]time.Time{}}
	})
	return s.sessions
}

func newSessionID() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (st *sessionStore) create() (string, time.Time, error) {
	id, err := newSessionID()
	if err != nil {
		return "", time.Time{}, err
	}
	exp := time.Now().Add(sessionTTL)
	st.mu.Lock()
	now := time.Now()
	for k, v := range st.data {
		if now.After(v) {
			delete(st.data, k)
		}
	}
	st.data[id] = exp
	st.mu.Unlock()
	return id, exp, nil
}

func (st *sessionStore) valid(id string) bool {
	if id == "" {
		return false
	}
	st.mu.Lock()
	exp, ok := st.data[id]
	st.mu.Unlock()
	return ok && time.Now().Before(exp)
}

func (st *sessionStore) remove(id string) {
	st.mu.Lock()
	delete(st.data, id)
	st.mu.Unlock()
}

func requestUsesHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) sessionCookie(w http.ResponseWriter, r *http.Request, id string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   requestUsesHTTPS(r),
		MaxAge:   int(time.Until(exp).Seconds()),
	})
}

func (s *Server) sessionCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token    string `json:"token"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("登录请求格式错误"))
		return
	}
	token := strings.TrimSpace(body.Token)
	tokenOK := token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.config.APIToken)) == 1
	s.passwordMu.RLock()
	defer s.passwordMu.RUnlock()
	userOK := s.config.AdminUser != "" && s.config.AdminPassword != "" && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(body.Username)), []byte(s.config.AdminUser)) == 1
	passOK := s.config.AdminPassword != "" && subtle.ConstantTimeCompare([]byte(body.Password), []byte(s.config.AdminPassword)) == 1
	if !tokenOK && !(userOK && passOK) {
		writeError(w, http.StatusUnauthorized, errors.New("用户名或密码错误"))
		return
	}
	id, exp, err := s.sessionMgr().create()
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("无法创建会话"))
		return
	}
	s.sessionCookie(w, r, id, exp)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "expires_at": exp, "password_change_required": s.config.AdminPassword == "admin"})
}

func (s *Server) sessionStatus(w http.ResponseWriter, r *http.Request) {
	s.passwordMu.RLock()
	defer s.passwordMu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": true, "password_change_required": s.config.AdminPassword == "admin"})
}

func (s *Server) sessionPasswordChange(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil || len(body.New) < 12 || len(body.New) > 256 {
		writeError(w, http.StatusBadRequest, errors.New("新密码长度须为 12 到 256 字符"))
		return
	}
	s.passwordMu.Lock()
	defer s.passwordMu.Unlock()
	if subtle.ConstantTimeCompare([]byte(body.Current), []byte(s.config.AdminPassword)) != 1 {
		writeError(w, http.StatusUnauthorized, errors.New("当前密码错误"))
		return
	}
	if s.config.DataDir == "" {
		writeError(w, http.StatusInternalServerError, errors.New("密码存储目录不可用"))
		return
	}
	path := filepath.Join(s.config.DataDir, "admin-password")
	tmp, err := os.CreateTemp(s.config.DataDir, ".admin-password-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("无法更新密码"))
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.WriteString(body.New + "\n")
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmpPath, path)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("无法更新密码"))
		return
	}
	s.config.AdminPassword = body.New
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) sessionDelete(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		s.sessionMgr().remove(c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   requestUsesHTTPS(r),
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) cookieSessionValid(r *http.Request) bool {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	return s.sessionMgr().valid(c.Value)
}
