package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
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
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("登录请求格式错误"))
		return
	}
	token := strings.TrimSpace(body.Token)
	if subtle.ConstantTimeCompare([]byte(token), []byte(s.config.APIToken)) != 1 {
		writeError(w, http.StatusUnauthorized, errors.New("Token 无效"))
		return
	}
	id, exp, err := s.sessionMgr().create()
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("无法创建会话"))
		return
	}
	s.sessionCookie(w, r, id, exp)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "expires_at": exp})
}

func (s *Server) sessionStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session": true})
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
