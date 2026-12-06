package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
)

// Stateless auth cookies.
//
// Both lock pages unlock the same way, with one scheme: the organizer's stats
// panel (/stats/{code}) and the voter's personal dashboard (/me) render an
// in-page form (no HTTP Basic auth, so no browser password popup) and a
// correct PIN sets one cookie holding "<subject>.<mac>" where
//
//	mac = hex(HMAC-SHA256(key: the bcrypt PinHash of that voting or account,
//	                      message: <prefix> + <subject>))
//
// The token needs no server secret: the bcrypt hash is stored in the DB, has a
// random salt and never leaves the server, so it works as the MAC key and the
// cookie cannot be forged without it. The server recomputes the expected value
// from the stored hash on every request and compares in constant time. A new
// PIN changes the hash and invalidates every outstanding cookie.
//
// Each caller owns its cookie name and message prefix, so the two cookies are
// not interchangeable: a stats cookie never opens a dashboard and vice versa.
const (
	// authCookieMaxAge is 30 days: an organizer or a voter can come back
	// without retyping the PIN for a month.
	authCookieMaxAge = 30 * 24 * 60 * 60
)

// authCookieMAC is the MAC of one cookie: the hex HMAC-SHA256 of
// prefix+subject, keyed by the stored bcrypt hash.
func authCookieMAC(pinHash, prefix, subject string) string {
	mac := hmac.New(sha256.New, []byte(pinHash))
	mac.Write([]byte(prefix + subject))
	return hex.EncodeToString(mac.Sum(nil))
}

// authCookieParts reads the named cookie of a request and splits its
// "<subject>.<mac>" value at the last dot (the hex MAC never contains one).
func authCookieParts(r *http.Request, name string) (subject, mac string, ok bool) {
	cookie, err := r.Cookie(name)
	if err != nil {
		return "", "", false
	}
	i := strings.LastIndex(cookie.Value, ".")
	if i <= 0 || i == len(cookie.Value)-1 {
		return "", "", false
	}
	return cookie.Value[:i], cookie.Value[i+1:], true
}

// setAuthCookie writes one of those cookies: HttpOnly, SameSite=Lax, 30 days,
// scoped to path, and not Secure (the app also runs on plain http://localhost).
func setAuthCookie(w http.ResponseWriter, name, value, path string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     path,
		MaxAge:   authCookieMaxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearAuthCookie ends the session that cookie carried: the browser is told to
// drop it (MaxAge < 0) on the same path and with the same attributes, so the
// next request arrives without it. Every surface that offers a login offers
// this too, which is what keeps "zalogowany do wylogowania" true.
func clearAuthCookie(w http.ResponseWriter, name, path string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     path,
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}
