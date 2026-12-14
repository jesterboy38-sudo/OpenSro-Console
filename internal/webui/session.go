/*
===========================================================================

session.go - the console's own login, independent of any game account

A signed, httpOnly cookie naming the console admin and an expiry, HMAC'd
with the server's SessionSecret (agentconfig.Config) so it can't be
forged without that secret. Nothing fancy: this app's whole attack
surface is "who can reach this port", and the real security boundary is
how the operator exposes ListenAddr (TLS reverse proxy, VPN, Tailscale,
same as they already do for everything else) - this cookie is about
telling two legitimate requests from the same browser apart from a
stranger's, not about defending the open internet by itself.

===========================================================================
*/
package webui

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const sessionCookieName = "opensro_console_session"
const sessionLifetime = 12 * time.Hour

func (s *Server) issueSession(w http.ResponseWriter, username string) {
	expires := time.Now().Add(sessionLifetime).Unix()
	payload := fmt.Sprintf("%s|%d", username, expires)
	signature := s.sign(payload)
	value := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + signature
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   s.cookieSecure,
		Expires:  time.Unix(expires, 0),
	})
}

func (s *Server) clearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}

// currentUser returns the signed-in console admin's username, or "" if
// the request carries no valid, unexpired session.
func (s *Server) currentUser(r *http.Request) string {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	parts := strings.SplitN(cookie.Value, ".", 2)
	if len(parts) != 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ""
	}
	payload := string(raw)
	if !hmac.Equal([]byte(s.sign(payload)), []byte(parts[1])) {
		return ""
	}
	fields := strings.SplitN(payload, "|", 2)
	if len(fields) != 2 {
		return ""
	}
	expires, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || time.Now().Unix() > expires {
		return ""
	}
	return fields[0]
}

func (s *Server) sign(payload string) string {
	mac := hmac.New(sha256.New, []byte(s.cfg.SessionSecret))
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// requireLogin wraps a handler so it 401s without a valid session, and
// otherwise makes the signed-in username available via r.Context() for
// audit fields (operator= on every grant/kick/settings change).
func (s *Server) requireLogin(next func(w http.ResponseWriter, r *http.Request, username string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		username := s.currentUser(r)
		if username == "" {
			http.Error(w, "sign in required", http.StatusUnauthorized)
			return
		}
		next(w, r, username)
	}
}
