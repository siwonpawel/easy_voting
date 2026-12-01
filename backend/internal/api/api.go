// Package api implements the HTTP API of the Easy Voting backend.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
}

// New creates a Server serving the given store.
func New(st store.Store, cfg Config) *Server {
	s := &Server{
		store:      st,
		esc:        cfg.ESCStore,
		staticDir:  cfg.StaticDir,
		publicBase: strings.TrimRight(cfg.PublicBaseURL, "/"),
		oembed:     voting.NewOEmbedClient(cfg.OEmbedBaseURL),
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
	return s
}

// Handler returns the fully wired http.Handler (routing, CORS, static files).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/votings/{votingKey}/submissions", s.handleCreateSubmission)
	mux.HandleFunc("GET /api/votings/{votingKey}/submissions", s.handleListSubmissions)
	mux.HandleFunc("GET /api/votings/{votingKey}/totals", s.handleTotals)
	mux.HandleFunc("GET /api/votings/{votingKey}/voters/{voterName}", s.handleVoterHistory)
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
	mux.HandleFunc("POST /stats/{code}/delete", s.handleStatsDeleteConfirmAsk)
	mux.HandleFunc("POST /stats/{code}/delete/confirm", s.handleStatsDelete)
	mux.HandleFunc("GET /v/{code}", s.handleShortLink) // public short link, works regardless of STATIC_DIR
	mux.HandleFunc("GET /me", s.handleMe)              // personal dashboard, always on
	if s.staticDir != "" {
		mux.Handle("/", http.FileServer(http.Dir(s.staticDir)))
	}
	if len(s.allowedOrigins) > 0 {
		return s.withCORS(mux)
	}
	return mux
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

type createSubmissionResponse struct {
	ID       int64 `json:"id"`
	Received int   `json:"received"`
}

type submissionResponse struct {
	ID        int64               `json:"id"`
	Voter     string              `json:"voter"`
	CreatedAt string              `json:"createdAt"`
	Ranked    []voting.RankedSong `json:"ranked"`
	Unranked  []voting.Song       `json:"unranked"`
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
}

type historyRankedSong struct {
	ID      string `json:"id"`
	Artist  string `json:"artist"`
	Title   string `json:"title"`
	Country string `json:"country"`
	Year    *int   `json:"year"`
	Points  int    `json:"points"`
}

type historyUnrankedSong struct {
	ID      string `json:"id"`
	Artist  string `json:"artist"`
	Title   string `json:"title"`
	Country string `json:"country"`
	Year    *int   `json:"year"`
}

type historyEntry struct {
	ID        int64                 `json:"id"`
	CreatedAt string                `json:"createdAt"`
	Ranked    []historyRankedSong   `json:"ranked"`
	Unranked  []historyUnrankedSong `json:"unranked"`
}

type voterHistoryResponse struct {
	Voter       string         `json:"voter"`
	Count       int            `json:"count"`
	Submissions []historyEntry `json:"submissions"`
}

type totalsResponse struct {
	Totals []totalEntry `json:"totals"`
}

// catalogIndex maps video ids to their catalog records.
type catalogIndex map[string]store.VotingSong

// songCatalog loads the catalog records of the managed voting with the
// given key (empty when there is none).
func (s *Server) songCatalog(r *http.Request, votingKey string) catalogIndex {
	songs, err := s.store.SongCatalogByKey(r.Context(), votingKey)
	if err != nil {
		return catalogIndex{}
	}
	idx := make(catalogIndex, len(songs))
	for _, song := range songs {
		idx[song.VideoID] = song
	}
	return idx
}

// songLabel renders the canonical label of a song: from the normalized
// catalog record, filling empty artist/title from the payload data.
func songLabel(song store.VotingSong, payloadArtist, payloadTitle string) string {
	artist, title := song.Artist, song.Title
	if artist == "" {
		artist = payloadArtist
	}
	if title == "" {
		title = payloadTitle
	}
	year := 0
	if song.Year != nil {
		year = *song.Year
	}
	return voting.FormatSongLabel(song.Country, year, artist, title, song.VideoID)
}

// payloadLabel renders the label when no catalog record exists.
func payloadLabel(videoID, artist, title string) string {
	return voting.FormatSongLabel("", 0, artist, title, videoID)
}

// --- handlers ---------------------------------------------------------------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	io.WriteString(w, "ok")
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

	payload, msg := buildPayload(ids, req)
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

	id, _, err := s.store.CreateSubmission(r.Context(), key, req.Code, acct, payload)
	if errors.Is(err, store.ErrInvalidPin) {
		writeError(w, http.StatusUnauthorized, "invalid pin")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store submission")
		return
	}
	writeJSON(w, http.StatusCreated, createSubmissionResponse{ID: id, Received: len(payload.Ranked)})
}

// handleVoterHistory returns one voter's submissions for a voting key,
// newest first (at most 50), with the total matching count.
func (s *Server) handleVoterHistory(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("votingKey")
	if _, err := voting.ValidateVotingKey(key); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	voter := strings.TrimSpace(r.PathValue("voterName"))
	subs, total, err := s.store.VoterSubmissions(r.Context(), key, voter, maxHistory)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list submissions")
		return
	}
	catalog := s.songCatalog(r, key)
	out := voterHistoryResponse{
		Voter:       voter,
		Count:       total,
		Submissions: make([]historyEntry, 0, len(subs)),
	}
	for _, sub := range subs {
		entry := historyEntry{
			ID:        sub.ID,
			CreatedAt: sub.CreatedAt.Format(time.RFC3339),
			Ranked:    make([]historyRankedSong, 0, len(sub.Payload.Ranked)),
			Unranked:  make([]historyUnrankedSong, 0, len(sub.Payload.Unranked)),
		}
		for _, rs := range sub.Payload.Ranked {
			country, year := catalogRow(catalog, rs.ID)
			entry.Ranked = append(entry.Ranked, historyRankedSong{
				ID: rs.ID, Artist: rs.Artist, Title: rs.Title,
				Country: country, Year: year, Points: rs.Points,
			})
		}
		for _, us := range sub.Payload.Unranked {
			country, year := catalogRow(catalog, us.ID)
			entry.Unranked = append(entry.Unranked, historyUnrankedSong{
				ID: us.ID, Artist: us.Artist, Title: us.Title,
				Country: country, Year: year,
			})
		}
		out.Submissions = append(out.Submissions, entry)
	}
	writeJSON(w, http.StatusOK, out)
}

// catalogRow returns the country/year of a catalog record (empty string /
// nil when unknown).
func catalogRow(catalog catalogIndex, videoID string) (string, *int) {
	if song, ok := catalog[videoID]; ok {
		return song.Country, song.Year
	}
	return "", nil
}

func (s *Server) handleListSubmissions(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("votingKey")
	if _, err := voting.ValidateVotingKey(key); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	subs, err := s.store.ListSubmissions(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list submissions")
		return
	}
	out := listSubmissionsResponse{VotingKey: key, Submissions: make([]submissionResponse, 0, len(subs))}
	for _, sub := range subs {
		out.Submissions = append(out.Submissions, submissionResponse{
			ID:        sub.ID,
			Voter:     sub.Payload.Voter,
			CreatedAt: sub.CreatedAt.Format(time.RFC3339),
			Ranked:    sub.Payload.Ranked,
			Unranked:  sub.Payload.Unranked,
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
	subs, err := s.store.ListSubmissions(r.Context(), key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to list submissions")
		return
	}
	totals := aggregateTotals(subs)
	// Additive: country/year from the managed voting's catalog, when the
	// voting has one.
	catalog := s.songCatalog(r, key)
	for i := range totals {
		if song, ok := catalog[totals[i].ID]; ok {
			totals[i].Country = song.Country
			totals[i].Year = song.Year
		}
	}
	writeJSON(w, http.StatusOK, totalsResponse{Totals: totals})
}

// aggregateTotals sums points across all submissions (oldest first) and takes
// artist/title from the latest submission containing the song.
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
		for _, rs := range sub.Payload.Ranked {
			e := get(rs.ID)
			e.Points += rs.Points
			e.Artist = rs.Artist
			e.Title = rs.Title
		}
		for _, us := range sub.Payload.Unranked {
			e := get(us.ID)
			e.Artist = us.Artist
			e.Title = us.Title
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
		return totals[i].ID < totals[j].ID
	})
	return totals
}

// buildPayload validates the request and computes the stored payload.
// It returns an empty message on success, or an English error message.
func buildPayload(ids []string, req submissionRequest) (voting.SubmissionPayload, string) {
	if utf8.RuneCountInString(req.Voter) > maxVoterLength {
		return voting.SubmissionPayload{}, "voter must be at most 200 characters"
	}
	if len(req.Ranked) == 0 {
		return voting.SubmissionPayload{}, "ranked must not be empty"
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
		return voting.SubmissionPayload{}, msg
	}
	if msg, ok := check(req.Unranked, "unranked"); !ok {
		return voting.SubmissionPayload{}, msg
	}

	total := len(req.Ranked) + len(req.Unranked)
	payload := voting.SubmissionPayload{
		Voter:    req.Voter,
		Total:    total,
		Ranked:   make([]voting.RankedSong, 0, len(req.Ranked)),
		Unranked: make([]voting.Song, 0, len(req.Unranked)),
	}
	for i, song := range req.Ranked {
		payload.Ranked = append(payload.Ranked, voting.RankedSong{
			Song:   voting.Song{ID: song.ID, Artist: song.Artist, Title: song.Title},
			Points: voting.PointsForPosition(i+1, total),
		})
	}
	for _, song := range req.Unranked {
		payload.Unranked = append(payload.Unranked, voting.Song{ID: song.ID, Artist: song.Artist, Title: song.Title})
	}
	return payload, ""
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
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	origins := make([]string, 0, len(parts))
	for _, p := range parts {
		if o := strings.TrimSpace(p); o != "" {
			origins = append(origins, o)
		}
	}
	return origins
}
