package webserver

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/leyvanah/sozvon/authlimit"
	"github.com/leyvanah/sozvon/group"
)

// The hosted gateway does not forward an Authorization header set by the
// page, so the host console cannot use Basic auth.  This endpoint takes the
// same credentials in a request body instead and hands back a signed cookie.
// The cookie carries only the username; the password is never stored in it.
const adminCookieName = "sozvon_admin"
const adminSessionSeconds = 8 * 60 * 60

var adminCookieSecret [32]byte

func init() {
	if _, err := rand.Read(adminCookieSecret[:]); err != nil {
		panic(err)
	}
}

func adminCookieValue(user string) string {
	mac := hmac.New(sha256.New, adminCookieSecret[:])
	mac.Write([]byte(user))
	return base64.RawURLEncoding.EncodeToString([]byte(user)) + "." +
		base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// adminFromCookie returns the signed-in administrator, or "" when the cookie
// is absent, forged, or the account has since lost its admin permission.
func adminFromCookie(r *http.Request) string {
	c, err := r.Cookie(adminCookieName)
	if err != nil {
		return ""
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 2 {
		return ""
	}
	user, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return ""
	}
	mac, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	want := hmac.New(sha256.New, adminCookieSecret[:])
	want.Write(user)
	if !hmac.Equal(mac, want.Sum(nil)) {
		return ""
	}

	conf, err := group.GetConfiguration()
	if err != nil {
		return ""
	}
	u, ok := conf.Users[string(user)]
	if !ok {
		return ""
	}
	if !slices.Contains(u.Permissions.Permissions(nil), "admin") {
		return ""
	}
	return string(user)
}

// secureCookie reports whether the request arrived over HTTPS, including
// through a proxy that terminates TLS (the gateway sets X-Forwarded-Proto).
func secureCookie(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func adminLoginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	key := authlimit.HostKey(remoteAddr(r))
	if banned, left := authlimit.Banned(key); banned {
		tooManyLogins(w, left)
		return
	}

	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := json.Unmarshal(body, &in); err != nil || in.Username == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	user := in.Username
	creds := group.ClientCredentials{Username: &user, Password: in.Password}
	if !isAdminOrExplicitPassword("", "", creds) {
		authlimit.Failure(key, "admin api")
		failAuthentication(w, "/galene-api/")
		return
	}
	authlimit.Reset(key)

	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    adminCookieValue(user),
		Path:     "/galene-api/",
		HttpOnly: true,
		Secure:   secureCookie(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   adminSessionSeconds,
	})
	w.WriteHeader(http.StatusOK)
}

// adminLogoutHandler drops the session; the browser discards the cookie too.
func adminLogoutHandler(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     adminCookieName,
		Value:    "",
		Path:     "/galene-api/",
		HttpOnly: true,
		Secure:   secureCookie(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	w.WriteHeader(http.StatusNoContent)
}
