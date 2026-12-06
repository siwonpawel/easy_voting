// Package api implements the HTTP API of the Easy Voting backend.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"easy-voting/backend/internal/store"
	"easy-voting/backend/internal/voting"
)

const (
	maxVoterLength = 200
	maxSongLength  = 300 // artist and title
	maxBodyBytes   = 1 << 20
	maxHistory     = 50 // submissions returned per voter history
)

var (
	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{3,64}$`)
	pinPattern      = regexp.MustCompile(`^[0-9]{4,8}$`)
)

// Config holds the server's optional behaviour toggles.
type Config struct {
	// AllowedOrigins enables CORS when non-empty. A single "*" makes the
	// server answer any origin; otherwise entries are full origins.
	AllowedOrigins []string
	// StaticDir, when non-empty, is served at / (API routes always win).
	StaticDir string
	// PublicBaseURL, when set, is the base used for short links (/v/...)
	// and the dashboard's link column, e.g. "https://vote.example.com".
	// When empty, the request's scheme and Host header are used.
	PublicBaseURL string
	// OEmbedBaseURL, when set, points the creation wizard's artist/title
	// prefill at a different oEmbed host (tests use a mock server).
	// Empty = https://www.youtube.com.
	OEmbedBaseURL string
	// ESCStore serves the Eurovision reference data (/api/esc/search and
	// the /esc browse pages). Nil keeps those routes answering 503 /
	// a short notice, so deployments without the imported dataset (and
	// the existing tests) keep working unchanged.
	ESCStore store.ESCStore
	// AdminUsers lists the accounts allowed into the admin panel (/admin),
	// matched case-insensitively. Empty keeps the whole panel answering 404:
	// no account is an admin, so the page does not exist.
	AdminUsers []string
	// Version is the release version reported on /healthz, e.g. "0.1.0".
	// Empty means an unversioned build ("dev").
	Version string
	// Location is the timezone the server reads and renders wall-clock form
	// values in: the wizard's and the panel's 24-hour date + time pairs, the
	// dates the pages display, and the countdown page's fallback sentence.
	// Nil means time.Local, i.e. the process's own zone — UTC on the deployed
	// image — which is the behaviour the server had before APP_TIMEZONE.
	Location *time.Location
}

// Server wires the HTTP handlers to a Store.
type Server struct {
	store          store.Store
	esc            store.ESCStore
	allowedOrigins map[string]bool
	allowAnyOrigin bool
	staticDir      string
	publicBase     string
	oembed         *voting.OEmbedClient
	version        string
	// loc is the timezone wall-clock form values are read and rendered in;
	// never nil, time.Local when Config.Location is unset.
	loc *time.Location
	// admins holds the lowercased usernames of Config.AdminUsers; nil or
	// empty means the admin panel is switched off.
	admins map[string]bool
}

// devVersion is what /healthz reports for a build without a release version
// baked in (a plain `go build` or `go run`, i.e. no `-X main.version`).
const devVersion = "dev"

// New creates a Server serving the given store.
func New(st store.Store, cfg Config) *Server {
	s := &Server{
		store:      st,
		esc:        cfg.ESCStore,
		staticDir:  cfg.StaticDir,
		publicBase: strings.TrimRight(cfg.PublicBaseURL, "/"),
		oembed:     voting.NewOEmbedClient(cfg.OEmbedBaseURL),
		version:    cfg.Version,
		loc:        cfg.Location,
	}
	if s.version == "" {
		s.version = devVersion
	}
	if s.loc == nil {
		s.loc = time.Local
	}
	if len(cfg.AllowedOrigins) > 0 {
		s.allowedOrigins = make(map[string]bool, len(cfg.AllowedOrigins))
		for _, o := range cfg.AllowedOrigins {
			if o == "*" {
				s.allowAnyOrigin = true
			}
			s.allowedOrigins[o] = true
		}
	}
	if len(cfg.AdminUsers) > 0 {
		s.admins = make(map[string]bool, len(cfg.AdminUsers))
		for _, u := range cfg.AdminUsers {
			if u = strings.ToLower(strings.TrimSpace(u)); u != "" {
				s.admins[u] = true
			}
		}
	}
	return s
}

// Handler returns the fully wired http.Handler (routing, CORS, static files).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/votings/{votingKey}/submissions", s.handleCreateSubmission)
	mux.HandleFunc("GET /api/votings/{votingKey}/submissions", s.handleListSubmissions)
	mux.HandleFunc("GET /api/votings/{votingKey}/totals", s.handleTotals)
	mux.HandleFunc("GET /api/votings/{votingKey}/voters/{voterName}", s.handleVoterHistory)
	// The home page's public lists of votings: still accepting votes, and
	// already closed. The literal paths are more specific than the
	// {votingKey} patterns above.
	mux.HandleFunc("GET /api/votings/open", s.handleOpenVotings)
	mux.HandleFunc("GET /api/votings/recent", s.handleRecentVotings)
	// The timing of one voting — started, deadline — for the send dialog's
	// countdown. The literal paths above are more specific, so they win.
	mux.HandleFunc("GET /api/votings/{votingKey}", s.handleVotingMeta)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	// Eurovision reference data: JSON search for the create-wizard picker
	// and the server-rendered browse pages.
	mux.HandleFunc("GET /api/esc/search", s.handleESCSearch)
	mux.HandleFunc("GET /api/esc/votes", s.handleESCVotes)
	mux.HandleFunc("GET /esc", s.handleESCIndex)
	mux.HandleFunc("GET /esc/{year}", s.handleESCYear)
	// The all-countries dashboard. Its literal path is more specific than
	// "/esc/{year}", so Go's mux routes /esc/stats here and every numeric year
	// to the edition page regardless of registration order.
	mux.HandleFunc("GET /esc/stats", s.handleESCStats)
	// Per-country statistics. "/esc/country" without a code is the jump form's
	// target; it redirects to the canonical "/esc/country/{code}" page.
	mux.HandleFunc("GET /esc/country", s.handleESCCountryJump)
	mux.HandleFunc("GET /esc/country/{code}", s.handleESCCountry)
	// Organizer side: public creation wizard and per-voting stats panels,
	// registered alongside the API routes so they win over static files.
	mux.HandleFunc("GET /create", s.handleCreatePage)
	mux.HandleFunc("POST /create", s.handleCreateBack)
	mux.HandleFunc("POST /create/preview", s.handleCreatePreview)
	mux.HandleFunc("POST /create/persist", s.handleCreatePersist)
	mux.HandleFunc("GET /stats/{code}", s.handleStatsPanel)
	mux.HandleFunc("POST /stats/{code}", s.handleStatsPin) // the in-page PIN form
	mux.HandleFunc("POST /stats/{code}/start", s.handleStatsStart)
	mux.HandleFunc("POST /stats/{code}/deadline", s.handleStatsDeadline)
	mux.HandleFunc("POST /stats/{code}/votes/delete", s.handleStatsVoteDeleteAsk)
	mux.HandleFunc("POST /stats/{code}/votes/delete/confirm", s.handleStatsVoteDelete)
	mux.HandleFunc("POST /stats/{code}/delete", s.handleStatsDeleteConfirmAsk)
	mux.HandleFunc("POST /stats/{code}/delete/confirm", s.handleStatsDelete)
	mux.HandleFunc("GET /v/{code}", s.handleShortLink) // public short link, works regardless of STATIC_DIR
	// The personal dashboard: an in-page login form like the stats panel's,
	// then one stateless cookie (no HTTP Basic auth, always on).
	mux.HandleFunc("GET /me", s.handleMe)
	mux.HandleFunc("POST /me", s.handleMeLogin)
	mux.HandleFunc("POST /me/logout", s.handleMeLogout)
	// The admin panel: the same user cookie, plus the account being listed in
	// ADMIN_USERS. Registered unconditionally — with no admins configured the
	// handlers answer 404, so the route never advertises itself.
	mux.HandleFunc("GET /admin", s.handleAdmin)
	mux.HandleFunc("POST /admin/esc/entry", s.handleAdminESCEntryUpdate)
	// The SPA's "Zaloguj się" panel: verifies a username + PIN pair so the
	// voting dialog can reuse that account (JSON, no cookie — the SPA keeps
	// the credentials for the tab).
	mux.HandleFunc("POST /api/login", s.handleLogin)
	// The same session, ended: the SPA's "Wyloguj" drops the browser cookie so
	// /me and the create wizard stop naming the account too.
	mux.HandleFunc("POST /api/logout", s.handleLogout)
	// The SPA's "Utwórz konto" panel: creates the account up front with the
	// same username + PIN rules, so a voter does not need a vote to get one.
	mux.HandleFunc("POST /api/register", s.handleRegister)
	if s.staticDir != "" {
		mux.Handle("/", s.staticHandler())
	}
	if len(s.allowedOrigins) > 0 {
		return s.withCORS(mux)
	}
	return mux
}

// staticHandler serves STATIC_DIR with revalidation forced on the SPA's own
// assets. Without Cache-Control a browser happily keeps index.html and app.js
// from a previous deploy (it has no ETag to compare), which showed up as a
// stale page after a release. `no-cache` stores them but revalidates every
// time, so http.FileServer's Last-Modified answers the usual 304 and nothing
// is re-downloaded unless it changed: the entry HTML (`/`, `*.html`) and the
// JS/CSS bundles (`/js/…`, `/css/…`) get the header; any other file in the
// directory keeps the default caching.
func (s *Server) staticHandler() http.Handler {
	files := http.FileServer(http.Dir(s.staticDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if needsRevalidation(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

// needsRevalidation reports whether a static path is one of the SPA's own
// entry points or bundles: its HTML, its JavaScript and its stylesheets.
func needsRevalidation(path string) bool {
	switch {
	case path == "" || path == "/":
		return true
	case strings.HasSuffix(path, ".html"):
		return true
	case strings.HasPrefix(path, "/js/"):
		return true
	case strings.HasPrefix(path, "/css/"):
		return true
	}
	return false
}

// --- request / response shapes -------------------------------------------

// songInput is one song entry of a POST body.
type songInput struct {
	ID     string `json:"id"`
	Artist string `json:"artist"`
	Title  string `json:"title"`
}

type submissionRequest struct {
	Voter    string      `json:"voter"`
	Ranked   []songInput `json:"ranked"`
	Unranked []songInput `json:"unranked"`
	Code     string      `json:"code"`     // optional: the managed voting's short code (?c=)
	Username string      `json:"username"` // optional: account username, together with pin
	Pin      string      `json:"pin"`      // optional: account PIN, together with username
}

// createSubmissionResponse is the answer to a stored submission. Updated
// marks the "newest wins" case: the voter had already voted in this voting and
// their earlier submission was replaced, not added to.
type createSubmissionResponse struct {
	ID       int64 `json:"id"`
	Received int   `json:"received"`
	Updated  bool  `json:"updated"`
}

// submissionResponse is one stored submission as the API serves it: the
// voter, the date and the votes read from song_votes, with the song names the
// voting's catalog knows.
type submissionResponse struct {
	ID        int64               `json:"id"`
	Voter     string              `json:"voter"`
	CreatedAt string              `json:"createdAt"`
	Ranked    []rankedSongEntry   `json:"ranked"`
	Unranked  []unrankedSongEntry `json:"unranked"`
}

type listSubmissionsResponse struct {
	VotingKey   string               `json:"votingKey"`
	Submissions []submissionResponse `json:"submissions"`
}

type totalEntry struct {
	ID      string `json:"id"`
	Artist  string `json:"artist"`
	Title   string `json:"title"`
	Country string `json:"country"`
	Year    *int   `json:"year"`
	Points  int    `json:"points"`
	// Votes is the number of submissions that gave the song points above
	// zero and Best the highest single score it received: the standings'
	// tie-breaks on equal points (js/logic/totals.js applies the same order
	// when it charts this payload).
	Votes int `json:"votes"`
	Best  int `json:"best"`
}

type rankedSongEntry struct {
	ID      string `json:"id"`
	Artist  string `json:"artist"`
	Title   string `json:"title"`
	Country string `json:"country"`
	Year    *int   `json:"year"`
	Points  int    `json:"points"`
}

type unrankedSongEntry struct {
	ID      string `json:"id"`
	Artist  string `json:"artist"`
	Title   string `json:"title"`
	Country string `json:"country"`
	Year    *int   `json:"year"`
}

type historyEntry struct {
	ID        int64               `json:"id"`
	CreatedAt string              `json:"createdAt"`
	Ranked    []rankedSongEntry   `json:"ranked"`
	Unranked  []unrankedSongEntry `json:"unranked"`
}

type voterHistoryResponse struct {
	Voter       string         `json:"voter"`
	Count       int            `json:"count"`
	Submissions []historyEntry `json:"submissions"`
}

type totalsResponse struct {
	Totals []totalEntry `json:"totals"`
}

// openVotingEntry is one still-open voting in the public home-page list.
type openVotingEntry struct {
	Code     string  `json:"code"`
	Title    string  `json:"title"`
	Deadline *string `json:"deadline"` // RFC3339, null when the voting has none
	// Voted tells the browser's own account whether it already sent a vote
	// here. It is null (absent) for a request without a session: the list is
	// public, and an anonymous visitor has no identity to look up.
	Voted *bool `json:"voted,omitempty"`
}

type openVotingsResponse struct {
	Votings []openVotingEntry `json:"votings"`
}

// voteLabel renders a vote's song label from the names the catalog stores
// (country/year/artist/title), falling back to the video id when the voting
// knows no record for it.
func voteLabel(v store.SongVote) string {
	year := 0
	if v.Year != nil {
		year = *v.Year
	}
	return voting.FormatSongLabel(v.Country, year, v.Artist, v.Title, v.VideoID)
}

// splitVotes separates a submission's normalized votes into ranked entries
// (ordered by position) and the unranked ones, and converts them for JSON.
func splitVotes(votes []store.SongVote) ([]rankedSongEntry, []unrankedSongEntry) {
	// Positions decide the ranking, so order them here instead of trusting
	// the query's ordering; unranked votes keep the query's order.
	ordered := make([]store.SongVote, len(votes))
	copy(ordered, votes)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Position == nil || ordered[j].Position == nil {
			return ordered[j].Position == nil && ordered[i].Position != nil
		}
		return *ordered[i].Position < *ordered[j].Position
	})
	ranked := make([]rankedSongEntry, 0, len(ordered))
	unranked := make([]unrankedSongEntry, 0, len(ordered))
	for _, v := range ordered {
		if v.Position == nil {
			unranked = append(unranked, unrankedSongEntry{
				ID: v.VideoID, Artist: v.Artist, Title: v.Title,
				Country: v.Country, Year: v.Year,
			})
			continue
		}
		ranked = append(ranked, rankedSongEntry{
			ID: v.VideoID, Artist: v.Artist, Title: v.Title,
			Country: v.Country, Year: v.Year, Points: v.Points,
		})
	}
	return ranked, unranked
}

// --- handlers ---------------------------------------------------------------

// healthResponse is the /healthz body: liveness plus the build's version.
type healthResponse struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

// handleHealth reports liveness and the build's version. The SPA probes this
// endpoint to decide whether a backend is reachable at the same origin, so it
// stays unauthenticated and cheap; only the 200 status matters to that probe.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok", Version: s.version})
}

func (s *Server) handleCreateSubmission(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("votingKey")
	ids, err := voting.ValidateVotingKey(key)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req submissionRequest
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	sub, msg := buildSubmission(ids, req)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	// Optional account: username and pin travel together or not at all.
	var acct *store.Account
	if req.Username != "" || req.Pin != "" {
		if !usernamePattern.MatchString(req.Username) || !pinPattern.MatchString(req.Pin) {
			writeError(w, http.StatusBadRequest, "username and pin must be provided together")
			return
		}
		acct = &store.Account{Username: req.Username, Pin: req.Pin}
	}

	// Optional deadline enforcement: only when a managed voting's code was
	// sent and that voting exists with a deadline in the past. Absent or
	// unknown codes behave exactly as before (old ?v= links keep working).
	if req.Code != "" {
		if voting, err := s.store.GetVoting(r.Context(), req.Code); err == nil {
			if voting.Deadline != nil && voting.Deadline.Before(time.Now()) {
				writeError(w, http.StatusGone, "voting deadline passed")
				return
			}
		}
	}

	// A voting scheduled for later accepts no votes yet. The code in the body
	// names it; a link without ?c= names it through its voting key instead, so
	// neither route can slip a vote into a voting that has not started.
	if v, ok := s.sendTargetVoting(r.Context(), req.Code, key); ok &&
		!v.Started(time.Now()) {
		writeError(w, http.StatusForbidden, notStartedMsg)
		return
	}

	stored, err := s.store.CreateSubmission(r.Context(), key, req.Code, acct, sub)
	if errors.Is(err, store.ErrInvalidPin) {
		writeError(w, http.StatusUnauthorized, "invalid pin")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store submission")
		return
	}
	writeJSON(w, http.StatusCreated, createSubmissionResponse{
		ID:       stored.ID,
		Received: len(sub.Ranked),
		Updated:  stored.Replaced,
	})
}

// handleVoterHistory returns one voter's submissions for a voting key,
// newest first (at most 50), with the total matching count.
func (s *Server) handleVoterHistory(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("votingKey")
	if _, err := voting.ValidateVotingKey(key); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.hiddenUntilStart(r.Context(), key) {
		writeError(w, http.StatusNotFound, hiddenVotingMsg)
		return
	}
	voter := strings.TrimSpace(r.PathValue("voterName"))
	subs, total, err := s.store.VoterSubmissions(r.Context(), key, voter, maxHistory)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list submissions")
		return
	}
	out := voterHistoryResponse{
		Voter:       voter,
		Count:       total,
		Submissions: make([]historyEntry, 0, len(subs)),
	}
	for _, sub := range subs {
		ranked, unranked := splitVotes(sub.Votes)
		out.Submissions = append(out.Submissions, historyEntry{
			ID:        sub.ID,
			CreatedAt: sub.CreatedAt.Format(time.RFC3339),
			Ranked:    ranked,
			Unranked:  unranked,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// notStartedMsg is the Polish answer of the send endpoint while a voting has
// not started yet (403). The SPA shows it in the dialog's status line, next to
// the closed-voting message it renders for 410.
const notStartedMsg = "Głosowanie jeszcze się nie rozpoczęło."

// hiddenVotingMsg is what the read endpoints answer for a voting that has not
// started yet: the plain 404 body an unknown key gets, so the voting's
// existence (and its title or vote count) never leaks.
const hiddenVotingMsg = "not found"

// sendTargetVoting resolves the managed voting a submission names: through the
// code in the body when the link carried one, else through the voting key.
// ok is false for an unknown code and for a key that was never created through
// the wizard (legacy ?v= links), which are exactly the cases nothing can be
// enforced on.
func (s *Server) sendTargetVoting(ctx context.Context, code, votingKey string) (store.Voting, bool) {
	if code != "" {
		if v, err := s.store.GetVoting(ctx, code); err == nil {
			return v, true
		}
	}
	if v, err := s.store.VotingByKey(ctx, votingKey); err == nil {
		return v, true
	}
	return store.Voting{}, false
}

// hiddenUntilStart reports whether the managed voting behind a voting key has
// not started yet, so the read endpoints answer 404: a voting scheduled for
// later must not exist for anybody but its creator (who sees it in /me and in
// the stats panel, both keyed by its code). A key without a managed voting
// (legacy ?v= links) is never hidden.
func (s *Server) hiddenUntilStart(ctx context.Context, votingKey string) bool {
	v, err := s.store.VotingByKey(ctx, votingKey)
	if err != nil {
		return false
	}
	return !v.Started(time.Now())
}

// handleOpenVotings serves the public list of votings that still accept
// votes: no deadline, or one in the future, newest first. No auth, no PIN, no
// vote data — just enough for the SPA home page to link to them.
func (s *Server) handleOpenVotings(w http.ResponseWriter, r *http.Request) {
	votings, err := s.store.OpenVotings(r.Context())
	s.writeVotingList(w, r, votings, err, "failed to list open votings")
}

// handleRecentVotings serves the closed half of that list: votings whose
// deadline has passed, the most recently closed first. The stats panel of a
// closed voting is public (no PIN), which is why the home page links to it.
func (s *Server) handleRecentVotings(w http.ResponseWriter, r *http.Request) {
	votings, err := s.store.RecentVotings(r.Context())
	s.writeVotingList(w, r, votings, err, "failed to list recent votings")
}

// writeVotingList renders one public voting list (open or recent) as JSON. A
// request carrying the browser's account session also gets each voting's
// `voted` flag: the home page then says which of them this account already
// voted in. Without a session the flag is absent, and the list stays exactly
// what an anonymous visitor gets.
func (s *Server) writeVotingList(w http.ResponseWriter, r *http.Request, votings []store.ListedVoting, err error, failure string) {
	if err != nil {
		writeError(w, http.StatusInternalServerError, failure)
		return
	}
	voted, known := s.votedVotingKeys(r)
	out := openVotingsResponse{Votings: make([]openVotingEntry, 0, len(votings))}
	for _, v := range votings {
		entry := openVotingEntry{Code: v.Code, Title: v.Title}
		if v.Deadline != nil {
			formatted := v.Deadline.Format(time.RFC3339)
			entry.Deadline = &formatted
		}
		if known {
			cast := s.votedIn(r, voted, v.Code)
			entry.Voted = &cast
		}
		out.Votings = append(out.Votings, entry)
	}
	writeJSON(w, http.StatusOK, out)
}

// votedVotingKeys reads what the browser's account already voted in, indexed by
// both the submission's voting key and its code — a submission carries its code
// only when the page knew it, so either one may be the only match. The second
// result is false when there is no account session (or the lookup failed), which
// is what makes the list omit the flag instead of claiming "not voted" for
// somebody it cannot identify.
func (s *Server) votedVotingKeys(r *http.Request) (map[string]bool, bool) {
	auth, found, err := s.meAccount(r)
	if err != nil || !found {
		return nil, false
	}
	subs, err := s.store.ListUserSubmissions(r.Context(), auth.Username)
	if err != nil {
		return nil, false
	}
	done := make(map[string]bool, len(subs)*2)
	for _, sub := range subs {
		if sub.VotingKey != "" {
			done[sub.VotingKey] = true
		}
		if sub.VotingCode != "" {
			done[sub.VotingCode] = true
		}
	}
	return done, true
}

// votedIn reports whether the account behind `voted` already voted in the
// voting with this code: by its code when the submission carries one, else by
// the code's voting key. Votings are few and short, so the extra lookup only
// happens for a voting the code index did not already match.
func (s *Server) votedIn(r *http.Request, voted map[string]bool, code string) bool {
	if voted[code] {
		return true
	}
	if len(voted) == 0 {
		return false
	}
	v, err := s.store.GetVoting(r.Context(), code)
	if err != nil || v.VotingKey == "" {
		return false
	}
	return voted[v.VotingKey]
}

func (s *Server) handleListSubmissions(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("votingKey")
	if _, err := voting.ValidateVotingKey(key); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.hiddenUntilStart(r.Context(), key) {
		writeError(w, http.StatusNotFound, hiddenVotingMsg)
		return
	}
	subs, err := s.store.ListSubmissions(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list submissions")
		return
	}
	out := listSubmissionsResponse{VotingKey: key, Submissions: make([]submissionResponse, 0, len(subs))}
	for _, sub := range subs {
		ranked, unranked := splitVotes(sub.Votes)
		out.Submissions = append(out.Submissions, submissionResponse{
			ID:        sub.ID,
			Voter:     sub.Voter,
			CreatedAt: sub.CreatedAt.Format(time.RFC3339),
			Ranked:    ranked,
			Unranked:  unranked,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleTotals(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("votingKey")
	if _, err := voting.ValidateVotingKey(key); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.hiddenUntilStart(r.Context(), key) {
		writeError(w, http.StatusNotFound, hiddenVotingMsg)
		return
	}
	subs, err := s.store.ListSubmissions(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list submissions")
		return
	}
	writeJSON(w, http.StatusOK, totalsResponse{Totals: aggregateTotals(subs)})
}

// aggregateTotals sums the points of the normalized votes across all
// submissions (oldest first); every song a submission mentions appears, with
// the catalog's names.
func aggregateTotals(subs []store.Submission) []totalEntry {
	entries := make(map[string]*totalEntry)
	var order []string
	get := func(id string) *totalEntry {
		e, ok := entries[id]
		if !ok {
			e = &totalEntry{ID: id}
			entries[id] = e
			order = append(order, id)
		}
		return e
	}
	for _, sub := range subs { // oldest first, so later writes win
		for _, v := range sub.Votes {
			e := get(v.VideoID)
			e.Artist = v.Artist
			e.Title = v.Title
			e.Country = v.Country
			e.Year = v.Year
			if v.Position != nil {
				e.Points += v.Points
			}
			if v.Points > 0 {
				e.Votes++
			}
			if v.Points > e.Best {
				e.Best = v.Points
			}
		}
	}
	totals := make([]totalEntry, 0, len(order))
	for _, id := range order {
		totals = append(totals, *entries[id])
	}
	sort.Slice(totals, func(i, j int) bool {
		if totals[i].Points != totals[j].Points {
			return totals[i].Points > totals[j].Points
		}
		if totals[i].Votes != totals[j].Votes {
			return totals[i].Votes > totals[j].Votes
		}
		if totals[i].Best != totals[j].Best {
			return totals[i].Best > totals[j].Best
		}
		return totals[i].ID < totals[j].ID
	})
	return totals
}

// buildSubmission validates the request and computes the votes to store.
// Points follow from the position in the ranking, exactly like the frontend's
// points.js. It returns an empty message on success, or an English error
// message.
func buildSubmission(ids []string, req submissionRequest) (voting.Submission, string) {
	if utf8.RuneCountInString(req.Voter) > maxVoterLength {
		return voting.Submission{}, "voter must be at most 200 characters"
	}
	if len(req.Ranked) == 0 {
		return voting.Submission{}, "ranked must not be empty"
	}
	idSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	seen := make(map[string]bool, len(req.Ranked)+len(req.Unranked))
	check := func(list []songInput, where string) (string, bool) {
		for i, song := range list {
			if !voting.ValidSongID(song.ID) {
				return fmt.Sprintf("%s[%d]: invalid song id", where, i), false
			}
			if !idSet[song.ID] {
				return fmt.Sprintf("%s[%d]: unknown song id %q", where, i, song.ID), false
			}
			if seen[song.ID] {
				return fmt.Sprintf("duplicate song id %q", song.ID), false
			}
			if utf8.RuneCountInString(song.Artist) > maxSongLength {
				return fmt.Sprintf("%s[%d]: artist must be at most 300 characters", where, i), false
			}
			if utf8.RuneCountInString(song.Title) > maxSongLength {
				return fmt.Sprintf("%s[%d]: title must be at most 300 characters", where, i), false
			}
			seen[song.ID] = true
		}
		return "", true
	}
	if msg, ok := check(req.Ranked, "ranked"); !ok {
		return voting.Submission{}, msg
	}
	if msg, ok := check(req.Unranked, "unranked"); !ok {
		return voting.Submission{}, msg
	}

	total := len(req.Ranked) + len(req.Unranked)
	sub := voting.Submission{
		Voter:    req.Voter,
		Ranked:   make([]voting.RankedSong, 0, len(req.Ranked)),
		Unranked: make([]voting.Song, 0, len(req.Unranked)),
	}
	for i, song := range req.Ranked {
		sub.Ranked = append(sub.Ranked, voting.RankedSong{
			Song:   voting.Song{ID: song.ID, Artist: song.Artist, Title: song.Title},
			Points: voting.PointsForPosition(i+1, total),
		})
	}
	for _, song := range req.Unranked {
		sub.Unranked = append(sub.Unranked, voting.Song{ID: song.ID, Artist: song.Artist, Title: song.Title})
	}
	return sub, ""
}

// --- helpers ---------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// --- CORS ------------------------------------------------------------------

// withCORS emits Access-Control-Allow-Origin on responses and answers OPTIONS
// preflights with 204 (allowed methods POST/GET, allowed header Content-Type).
func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		allow := s.allowOrigin(origin)
		if allow != "" {
			w.Header().Set("Access-Control-Allow-Origin", allow)
			w.Header().Add("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) allowOrigin(origin string) string {
	if s.allowAnyOrigin {
		return "*"
	}
	if origin != "" && s.allowedOrigins[origin] {
		return origin
	}
	return ""
}

// ParseOrigins splits a comma-separated ALLOWED_ORIGINS value, trimming spaces
// and dropping empty entries.
func ParseOrigins(value string) []string {
	return splitCommaList(value)
}

// ParseAdminUsers splits a comma-separated ADMIN_USERS value the same way. The
// comparison against an account's username is case-insensitive (see isAdmin),
// so the configured spelling does not have to match the stored one.
func ParseAdminUsers(value string) []string {
	return splitCommaList(value)
}

// splitCommaList splits one of the server's comma-separated env values,
// trimming spaces and dropping empty entries.
func splitCommaList(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	items := make([]string, 0, len(parts))
	for _, p := range parts {
		if item := strings.TrimSpace(p); item != "" {
			items = append(items, item)
		}
	}
	return items
}
