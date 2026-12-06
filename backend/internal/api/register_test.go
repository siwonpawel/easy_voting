package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// The create-account endpoint: POST /api/register makes the account right away
// (username, PIN and an optional display name), answers what /api/login would
// answer, and refuses a taken username with 409 instead of the login's 401.

func registerBody(username, pin, displayName string) string {
	body := `{"username":` + jsonString(username) + `,"pin":` + jsonString(pin)
	if displayName != "" {
		body += `,"displayName":` + jsonString(displayName)
	}
	return body + `}`
}

func TestRegisterCreatesAccount(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	code, body, hdr := postJSON(t, ts, "/api/register", registerBody("nowa.ola", "1234", "Ola Nowak"))
	if code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	if got := hdr.Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Errorf("Content-Type = %q", got)
	}
	var created loginResponse
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if created.Username != "nowa.ola" || created.DisplayName != "Ola Nowak" {
		t.Errorf("response = %+v, want nowa.ola / Ola Nowak", created)
	}
	// The body carries no PIN and no hash: the SPA keeps the PIN it typed.
	if strings.Contains(body, "1234") || strings.Contains(body, "pin") {
		t.Errorf("response leaks credentials: %s", body)
	}

	// The account really exists, with the PIN that was registered.
	auth, err := st.GetUserAuth(ctx, "nowa.ola")
	if err != nil {
		t.Fatalf("account not created: %v", err)
	}
	if auth.DisplayName != "Ola Nowak" {
		t.Errorf("display name = %q, want Ola Nowak", auth.DisplayName)
	}
	if bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte("1234")) != nil {
		t.Error("pin hash does not verify against 1234")
	}

	// And the login endpoint accepts the very same pair.
	loginCode, loginBody, _ := postJSON(t, ts, "/api/login", `{"username":"nowa.ola","pin":"1234"}`)
	if loginCode != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", loginCode, loginBody)
	}
	var logged loginResponse
	if err := json.Unmarshal([]byte(loginBody), &logged); err != nil {
		t.Fatalf("bad login JSON: %v (%s)", err, loginBody)
	}
	if logged != created {
		t.Errorf("login = %+v, register = %+v; they must agree", logged, created)
	}
}

func TestRegisterWithoutDisplayName(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	code, body, _ := postJSON(t, ts, "/api/register", `{"username":"bez.imienia","pin":"4321"}`)
	if code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var created loginResponse
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	// No name given, so the account has none: the SPA shows the username then,
	// exactly as an account created by a vote behaves.
	if created.Username != "bez.imienia" || created.DisplayName != "" {
		t.Errorf("response = %+v, want bez.imienia with an empty display name", created)
	}
	auth, err := st.GetUserAuth(context.Background(), "bez.imienia")
	if err != nil {
		t.Fatalf("account not created: %v", err)
	}
	if auth.DisplayName != "" {
		t.Errorf("display name = %q, want empty", auth.DisplayName)
	}
}

func TestRegisterDuplicate(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	if code, body, _ := postJSON(t, ts, "/api/register", registerBody("ola.n", "1234", "Ola")); code != http.StatusCreated {
		t.Fatalf("first register status = %d, body = %s", code, body)
	}

	// The same name again — with the same PIN or another one — is a conflict
	// with a Polish message, never a 401 and never a rewrite of the account.
	for _, pin := range []string{"1234", "9999"} {
		code, body, _ := postJSON(t, ts, "/api/register", registerBody("ola.n", pin, "Ktoś Inny"))
		if code != http.StatusConflict {
			t.Fatalf("pin %s: status = %d, want 409 (body %s)", pin, code, body)
		}
		if !strings.Contains(body, registerAccountExistsMsg) {
			t.Errorf("pin %s: body = %s, want %q", pin, body, registerAccountExistsMsg)
		}
	}

	// The account kept its first PIN and its first display name.
	auth, err := st.GetUserAuth(context.Background(), "ola.n")
	if err != nil {
		t.Fatalf("account gone: %v", err)
	}
	if auth.DisplayName != "Ola" {
		t.Errorf("display name = %q, want Ola", auth.DisplayName)
	}
	if bcrypt.CompareHashAndPassword([]byte(auth.PinHash), []byte("1234")) != nil {
		t.Error("the refused registration changed the PIN")
	}
}

func TestRegisterValidation(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	tests := []struct {
		name string
		body string
		want string
	}{
		{"username too short", `{"username":"ab","pin":"1234"}`, registerUsernameMsg},
		{"username with a space", `{"username":"ola n","pin":"1234"}`, registerUsernameMsg},
		{"username missing", `{"pin":"1234"}`, registerUsernameMsg},
		{"pin too short", `{"username":"ola.n","pin":"123"}`, registerPinMsg},
		{"pin letters", `{"username":"ola.n","pin":"abcd"}`, registerPinMsg},
		{"pin missing", `{"username":"ola.n"}`, registerPinMsg},
		{"display name too short", `{"username":"ola.n","pin":"1234","displayName":"O"}`, registerDisplayNameMsg},
		{"display name too long", `{"username":"ola.n","pin":"1234","displayName":"` + strings.Repeat("x", 65) + `"}`, registerDisplayNameMsg},
		{"broken JSON", `{"username":`, registerInvalidJSONMsg},
	}
	for _, tc := range tests {
		code, body, _ := postJSON(t, ts, "/api/register", tc.body)
		if code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400 (body %s)", tc.name, code, body)
			continue
		}
		if !strings.Contains(body, tc.want) {
			t.Errorf("%s: body = %s, want %q", tc.name, body, tc.want)
		}
	}

	// None of the refused forms created an account.
	if code, body, _ := postJSON(t, ts, "/api/login", `{"username":"ola.n","pin":"1234"}`); code != http.StatusUnauthorized {
		t.Errorf("a refused registration left an account behind: status %d, body %s", code, body)
	}
}

func TestRegisteredAccountVotes(t *testing.T) {
	ctx := context.Background()
	ts, st := newTestServer(Config{})
	defer ts.Close()

	if code, body, _ := postJSON(t, ts, "/api/register", registerBody("ola.n", "1234", "Ola Nowak")); code != http.StatusCreated {
		t.Fatalf("register status = %d, body = %s", code, body)
	}
	// The dialog sends the session's username + PIN with the submission, so a
	// registered account votes without asking anything else.
	code, body := submitWithAccount(t, ts, "aaaaaaaaaaa", "ola.n", "1234", "Ola Nowak", "aaaaaaaaaaa")
	if code != http.StatusCreated {
		t.Fatalf("vote status = %d, body = %s", code, body)
	}
	subs, err := st.ListUserSubmissions(ctx, "ola.n")
	if err != nil || len(subs) != 1 {
		t.Fatalf("user submissions = %d (err %v), want 1", len(subs), err)
	}
	if subs[0].Voter != "Ola Nowak" {
		t.Errorf("linked submission voter = %q, want Ola Nowak", subs[0].Voter)
	}
}
