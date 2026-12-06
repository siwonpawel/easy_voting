package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"easy-voting/backend/internal/store"
	"easy-voting/backend/internal/voting"
)

// fakeSongVote is the fake's song_votes row shape.
type fakeSongVote struct {
	VideoID  string
	Position *int // nil = unranked
	Points   int
}

// fakeUser mirrors a users row.
type fakeUser struct {
	Username    string
	PinHash     string
	DisplayName string
}

// fakeSongRecord mirrors a songs row: the canonical song record, shared
// across votings by (country, year) identity.
type fakeSongRecord struct {
	Country string
	Year    int
	Artist  string
	Title   string
}

// fakeCatalogSong mirrors a voting_songs row: song_id links to the
// canonical record (nil = unlinked, fallback artist/title used).
type fakeCatalogSong struct {
	VideoID  string
	Position int
	SongID   *int64
	Artist   string
	Title    string
}

// memStore is an in-memory fake of store.Store for handler tests.
type memStore struct {
	mu      sync.Mutex
	items   []store.Submission
	nextID  int64
	failErr error
	// timeFn, when set, overrides the createdAt assigned to the next
	// submissions (used to test ListVotings ordering).
	timeFn func(id int64) time.Time
	// managed votings (code -> voting, plus insertion order)
	votings     map[string]store.Voting
	votingOrder []string
	// user accounts
	users map[string]*fakeUser
	// canonical song records (songs table) and their (country, year) index
	songs     map[int64]*fakeSongRecord
	songIndex map[string]int64
	nextSong  int64
	// normalized data: song catalog per voting code and song_votes per
	// submission id (what the postgres store keeps in voting_songs/song_votes)
	catalogs  map[string][]fakeCatalogSong
	songVotes map[int64][]fakeSongVote
}

// songIndexKey is the identity of a canonical song record.
func songIndexKey(country string, year int) string {
	return country + "\x00" + strconv.Itoa(year)
}

// resolveCatalogRow renders a voting_songs row the way the postgres joins
// do: linked rows through their canonical record, unlinked rows through
// the fallback artist/title. Callers must hold m.mu (or be single
// threaded with the server quiet, as tests are after their requests).
func (m *memStore) resolveCatalogRow(s fakeCatalogSong) store.VotingSong {
	out := store.VotingSong{VideoID: s.VideoID, Position: s.Position}
	if s.SongID != nil {
		rec := m.songs[*s.SongID]
		out.Country = rec.Country
		y := rec.Year
		out.Year = &y
		out.Artist = rec.Artist
		out.Title = rec.Title
	} else {
		out.Artist = s.Artist
		out.Title = s.Title
	}
	return out
}

// CreateSubmission mirrors the postgres replacement rule: only the newest
// submission of a voter counts. Anonymous rows of the same voter name are
// removed, and an account also clears its own older rows (any voter name);
// rows linked to another account are never touched.
func (m *memStore) CreateSubmission(_ context.Context, votingKey, code string, acct *store.Account, sub voting.Submission) (store.StoredSubmission, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return store.StoredSubmission{}, m.failErr
	}
	m.nextID++
	id := m.nextID
	createdAt := time.Date(2025, 5, 17, 20, 0, int(id), 0, time.UTC)
	if m.timeFn != nil {
		createdAt = m.timeFn(id)
	}

	// Attach the managed voting only when the code matches the key.
	attached := ""
	if code != "" {
		if v, ok := m.votings[code]; ok && v.VotingKey == votingKey {
			attached = code
		}
	}

	// User account: verify the PIN or create the user on first use.
	userID := ""
	if acct != nil {
		u, ok := m.users[acct.Username]
		if !ok {
			hash, err := bcrypt.GenerateFromPassword([]byte(acct.Pin), bcrypt.MinCost)
			if err != nil {
				return store.StoredSubmission{}, err
			}
			u = &fakeUser{Username: acct.Username, PinHash: string(hash), DisplayName: sub.Voter}
			m.users[acct.Username] = u
		} else if bcrypt.CompareHashAndPassword([]byte(u.PinHash), []byte(acct.Pin)) != nil {
			return store.StoredSubmission{}, store.ErrInvalidPin
		} else if u.DisplayName == "" {
			u.DisplayName = sub.Voter
		}
		userID = acct.Username
	}

	// Newest wins: drop the earlier rows this submission replaces.
	replaced := 0
	kept := m.items[:0]
	for _, it := range m.items {
		drop := false
		if it.VotingKey == votingKey {
			if it.UserID == "" && it.Voter == sub.Voter {
				drop = true
			}
			if userID != "" && it.UserID == userID {
				drop = true
			}
		}
		if drop {
			replaced++
			delete(m.songVotes, it.ID)
			continue
		}
		kept = append(kept, it)
	}
	m.items = kept

	m.items = append(m.items, store.Submission{
		ID: id, VotingKey: votingKey, UserID: userID, Voter: sub.Voter, CreatedAt: createdAt,
	})

	// song_votes rows (ranked carry position + points, unranked carry 0).
	// Nothing else is stored: the votes are the only copy of the ranking.
	votes := make([]fakeSongVote, 0, len(sub.Ranked)+len(sub.Unranked))
	for i, rs := range sub.Ranked {
		pos := i + 1
		votes = append(votes, fakeSongVote{VideoID: rs.ID, Position: &pos, Points: rs.Points})
	}
	for _, us := range sub.Unranked {
		votes = append(votes, fakeSongVote{VideoID: us.ID, Position: nil, Points: 0})
	}
	m.songVotes[id] = votes

	// Fill empty catalog names from the submitted song names (never
	// overwrite): unlinked rows via their fallback columns, linked rows
	// through their canonical record.
	if attached != "" {
		catalog := m.catalogs[attached]
		names := map[string]voting.Song{}
		for _, rs := range sub.Ranked {
			names[rs.ID] = rs.Song
		}
		for _, us := range sub.Unranked {
			names[us.ID] = us
		}
		for i, song := range catalog {
			n, ok := names[song.VideoID]
			if !ok {
				continue
			}
			if song.SongID != nil {
				rec := m.songs[*song.SongID]
				if rec.Artist == "" {
					rec.Artist = n.Artist
				}
				if rec.Title == "" {
					rec.Title = n.Title
				}
			} else {
				if song.Artist == "" {
					song.Artist = n.Artist
				}
				if song.Title == "" {
					song.Title = n.Title
				}
				catalog[i] = song
			}
		}
		m.catalogs[attached] = catalog
	}
	return store.StoredSubmission{ID: id, CreatedAt: createdAt, Replaced: replaced > 0}, nil
}

func (m *memStore) ListSubmissions(_ context.Context, votingKey string) ([]store.Submission, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.Submission{}
	for _, it := range m.items {
		if it.VotingKey == votingKey {
			it.Votes = m.resolveVotes(it.VotingKey, it.ID)
			out = append(out, it)
		}
	}
	return out, nil
}

// seedSubmission appends one submission straight into the fake store, the way
// an older database may already hold several rows for one voter (written
// before the "newest wins" rule). It deliberately bypasses CreateSubmission's
// replacement, so the history/truncation paths keep their coverage.
func seedSubmission(t *testing.T, st *memStore, votingKey, voter, topID string) int64 {
	t.Helper()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.nextID++
	id := st.nextID
	createdAt := time.Date(2025, 5, 17, 20, 0, int(id), 0, time.UTC)
	st.items = append(st.items, store.Submission{
		ID: id, VotingKey: votingKey, Voter: voter, CreatedAt: createdAt,
	})
	pos := 1
	st.songVotes[id] = []fakeSongVote{
		{VideoID: topID, Position: &pos, Points: 12},
		{VideoID: "bbbbbbbbbbb", Position: nil, Points: 0},
	}
	return id
}

// resolveVotes renders one submission's song_votes rows the way the postgres
// joins do: names from the catalog of the managed voting with the submission's
// voting key, empty when no catalog matches. Callers must hold m.mu.
func (m *memStore) resolveVotes(votingKey string, id int64) []store.SongVote {
	rows := m.songVotes[id]
	if len(rows) == 0 {
		return nil
	}
	catalog := map[string]store.VotingSong{}
	for _, v := range m.votings {
		if v.VotingKey != votingKey {
			continue
		}
		for _, row := range m.catalogs[v.Code] {
			catalog[row.VideoID] = m.resolveCatalogRow(row)
		}
	}
	out := make([]store.SongVote, 0, len(rows))
	for _, r := range rows {
		vote := store.SongVote{VideoID: r.VideoID, Position: r.Position, Points: r.Points}
		if song, ok := catalog[r.VideoID]; ok {
			vote.Country = song.Country
			vote.Year = song.Year
			vote.Artist = song.Artist
			vote.Title = song.Title
		}
		out = append(out, vote)
	}
	return out
}

func (m *memStore) ListVotings(_ context.Context) ([]store.VotingSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := map[string]int{}
	first := map[string]time.Time{}
	for _, it := range m.items {
		counts[it.VotingKey]++
		if t, ok := first[it.VotingKey]; !ok || it.CreatedAt.Before(t) {
			first[it.VotingKey] = it.CreatedAt
		}
	}
	out := make([]store.VotingSummary, 0, len(counts))
	for key, n := range counts {
		out = append(out, store.VotingSummary{VotingKey: key, Submissions: n})
	}
	sort.Slice(out, func(i, j int) bool {
		fi, fj := first[out[i].VotingKey], first[out[j].VotingKey]
		if !fi.Equal(fj) {
			return fi.Before(fj)
		}
		return out[i].VotingKey < out[j].VotingKey
	})
	return out, nil
}

func (m *memStore) CreateVoting(_ context.Context, title, videoIDs string, deadline *time.Time) (store.Voting, error) {
	ids := strings.Split(videoIDs, ",")
	songs := make([]store.NewSong, 0, len(ids))
	for _, id := range ids {
		songs = append(songs, store.NewSong{VideoID: id})
	}
	return m.CreateVotingWithSongs(context.Background(), title, songs, "", deadline, nil, "")
}

// CreateVotingWithSongs mirrors the postgres implementation: a nil start date
// means "starts now", and createdBy names an account that must already exist.
func (m *memStore) CreateVotingWithSongs(_ context.Context, title string, songs []store.NewSong, pinHash string, deadline *time.Time, startsAt *time.Time, createdBy string) (store.Voting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return store.Voting{}, m.failErr
	}
	m.nextID++
	createdAt := time.Date(2025, 5, 17, 22, 0, int(m.nextID), 0, time.UTC)
	if m.timeFn != nil {
		createdAt = m.timeFn(m.nextID)
	}
	var code string
	for attempt := 0; ; attempt++ {
		c, err := store.GenerateVotingCode()
		if err != nil {
			return store.Voting{}, err
		}
		if _, exists := m.votings[c]; !exists {
			code = c
			break
		}
		if attempt > 10 {
			return store.Voting{}, errors.New("code generation exhausted")
		}
	}
	ids := make([]string, 0, len(songs))
	catalog := make([]fakeCatalogSong, 0, len(songs))
	for i, song := range songs {
		ids = append(ids, song.VideoID)
		row := fakeCatalogSong{VideoID: song.VideoID, Position: i + 1}
		// Canonical record for songs carrying a (country, year)
		// identity: upsert shared across votings, non-empty review
		// values win; linked rows keep empty fallback columns.
		if song.Country != "" && song.Year != 0 {
			key := songIndexKey(song.Country, song.Year)
			var id int64
			if existing, ok := m.songIndex[key]; ok {
				id = existing
				rec := m.songs[id]
				if song.Artist != "" {
					rec.Artist = song.Artist
				}
				if song.Title != "" {
					rec.Title = song.Title
				}
			} else {
				m.nextSong++
				id = m.nextSong
				m.songIndex[key] = id
				m.songs[id] = &fakeSongRecord{
					Country: song.Country, Year: song.Year,
					Artist: song.Artist, Title: song.Title,
				}
			}
			row.SongID = &id
		} else {
			row.Artist = song.Artist
			row.Title = song.Title
		}
		catalog = append(catalog, row)
	}
	videoIDs := strings.Join(ids, ",")
	start := createdAt
	if startsAt != nil {
		start = *startsAt
	}
	v := store.Voting{
		Code: code, Title: title, VideoIDs: videoIDs,
		VotingKey: voting.VotingKeyFromIDs(ids), PinHash: pinHash, Deadline: deadline,
		StartsAt: start, CreatedBy: createdBy, CreatedAt: createdAt,
	}
	m.votings[code] = v
	m.votingOrder = append(m.votingOrder, code)
	m.catalogs[code] = catalog
	return v, nil
}

func (m *memStore) GetVoting(_ context.Context, code string) (store.Voting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.votings[code]
	if !ok {
		return store.Voting{}, fmt.Errorf("voting %q: %w", code, store.ErrNotFound)
	}
	return v, nil
}

// VotingByKey mirrors the postgres implementation: the managed voting with
// that canonical key, ErrNotFound for a key the wizard never produced.
func (m *memStore) VotingByKey(_ context.Context, votingKey string) (store.Voting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, code := range m.votingOrder {
		if v := m.votings[code]; v.VotingKey == votingKey {
			return v, nil
		}
	}
	return store.Voting{}, fmt.Errorf("voting key %q: %w", votingKey, store.ErrNotFound)
}

// ListUserCreatedVotings mirrors the postgres implementation: every voting the
// account created, newest first, codes breaking ties.
func (m *memStore) ListUserCreatedVotings(_ context.Context, username string) ([]store.CreatedVoting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.CreatedVoting{}
	for _, code := range m.votingOrder {
		v := m.votings[code]
		if v.CreatedBy != username {
			continue
		}
		out = append(out, store.CreatedVoting{
			Code: v.Code, Title: v.Title, StartsAt: v.StartsAt, Deadline: v.Deadline,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		ci, cj := m.votings[out[i].Code].CreatedAt, m.votings[out[j].Code].CreatedAt
		if !ci.Equal(cj) {
			return ci.After(cj)
		}
		return out[i].Code > out[j].Code
	})
	return out, nil
}

func (m *memStore) ListAllVotings(_ context.Context) ([]store.Voting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.Voting, 0, len(m.votingOrder))
	for _, code := range m.votingOrder {
		out = append(out, m.votings[code])
	}
	return out, nil
}

func (m *memStore) DeleteVoting(_ context.Context, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.votings, code)
	delete(m.catalogs, code)
	m.votingOrder = append([]string{}, filterString(m.votingOrder, code)...)
	return nil
}

// DeleteSubmission mirrors the postgres implementation: one submission of the
// voting with that code (matched through its voting key), with its votes; an
// id of another voting or of no submission reports false and changes nothing.
// The account the submission was linked to goes too when no submission of any
// voting is left pointing at it (the postgres store's DeleteOrphanUser).
func (m *memStore) DeleteSubmission(_ context.Context, votingCode string, submissionID int64) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failErr != nil {
		return false, m.failErr
	}
	v, ok := m.votings[votingCode]
	if !ok {
		return false, nil
	}
	kept := make([]store.Submission, 0, len(m.items))
	found := false
	owner := ""
	for _, it := range m.items {
		if it.ID == submissionID && it.VotingKey == v.VotingKey {
			found = true
			owner = it.UserID
			continue
		}
		kept = append(kept, it)
	}
	if !found {
		return false, nil
	}
	m.items = kept
	delete(m.songVotes, submissionID)
	if owner != "" && !m.userHasSubmissions(owner) && !m.userCreatedVotings(owner) {
		delete(m.users, owner)
	}
	return true, nil
}

// userCreatedVotings reports whether the account created any voting, which
// keeps it alive like a remaining submission does (the DeleteOrphanUser rule).
// Callers must hold m.mu.
func (m *memStore) userCreatedVotings(username string) bool {
	for _, v := range m.votings {
		if v.CreatedBy == username {
			return true
		}
	}
	return false
}

// userHasSubmissions reports whether any submission of any voting is still
// linked to the account. Callers must hold m.mu.
func (m *memStore) userHasSubmissions(username string) bool {
	for _, it := range m.items {
		if it.UserID == username {
			return true
		}
	}
	return false
}

// SetVotingDeadline mirrors the postgres implementation: only the deadline of
// the voting changes (nil clears it).
func (m *memStore) SetVotingDeadline(_ context.Context, code string, deadline *time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.votings[code]
	if !ok {
		return fmt.Errorf("voting %q: %w", code, store.ErrNotFound)
	}
	v.Deadline = deadline
	m.votings[code] = v
	return nil
}

// SetVotingStart mirrors the postgres implementation: only the start date of
// the voting changes, and "start now" passes the current time.
func (m *memStore) SetVotingStart(_ context.Context, code string, startsAt time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.votings[code]
	if !ok {
		return fmt.Errorf("voting %q: %w", code, store.ErrNotFound)
	}
	v.StartsAt = startsAt
	m.votings[code] = v
	return nil
}

// EnsureUser mirrors the postgres implementation: the account is created on
// first use and its PIN verified afterwards (ErrInvalidPin on a mismatch).
func (m *memStore) EnsureUser(_ context.Context, acct store.Account) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.users[acct.Username]; ok {
		if bcrypt.CompareHashAndPassword([]byte(u.PinHash), []byte(acct.Pin)) != nil {
			return store.ErrInvalidPin
		}
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(acct.Pin), bcrypt.MinCost)
	if err != nil {
		return err
	}
	m.users[acct.Username] = &fakeUser{
		Username:    acct.Username,
		PinHash:     string(hash),
		DisplayName: acct.DisplayName,
	}
	return nil
}

// VoterSubmissions mirrors the postgres implementation: newest first,
// capped at limit, with the total matching count.
func (m *memStore) VoterSubmissions(_ context.Context, votingKey, voter string, limit int) ([]store.Submission, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var matches []store.Submission
	for _, it := range m.items {
		if it.VotingKey == votingKey && it.Voter == voter {
			it.Votes = m.resolveVotes(it.VotingKey, it.ID)
			matches = append(matches, it)
		}
	}
	total := len(matches)
	// newest first: created_at desc, id desc
	sort.Slice(matches, func(i, j int) bool {
		if !matches[i].CreatedAt.Equal(matches[j].CreatedAt) {
			return matches[i].CreatedAt.After(matches[j].CreatedAt)
		}
		return matches[i].ID > matches[j].ID
	})
	if limit >= 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, total, nil
}

// GetUserAuth mirrors the postgres implementation.
func (m *memStore) GetUserAuth(_ context.Context, username string) (store.UserAuth, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[username]
	if !ok {
		return store.UserAuth{}, fmt.Errorf("user %q: %w", username, store.ErrNotFound)
	}
	return store.UserAuth{Username: u.Username, PinHash: u.PinHash, DisplayName: u.DisplayName}, nil
}

// ListUserSubmissions mirrors the postgres implementation: all of a user's
// submissions, newest first, with the managed voting's short code and title
// when its key matches (the fake attaches voting_code only on an exact key
// match).
func (m *memStore) ListUserSubmissions(_ context.Context, username string) ([]store.UserSubmission, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	subs := []store.UserSubmission{}
	for _, it := range m.items {
		if it.UserID != username {
			continue
		}
		code, title := "", ""
		for _, v := range m.votings {
			if v.VotingKey == it.VotingKey {
				code, title = v.Code, v.Title
				break
			}
		}
		subs = append(subs, store.UserSubmission{
			ID: it.ID, CreatedAt: it.CreatedAt, VotingKey: it.VotingKey,
			VotingCode: code, VotingTitle: title, Voter: it.Voter,
			Votes: m.resolveVotes(it.VotingKey, it.ID),
		})
	}
	sort.Slice(subs, func(i, j int) bool {
		if !subs[i].CreatedAt.Equal(subs[j].CreatedAt) {
			return subs[i].CreatedAt.After(subs[j].CreatedAt)
		}
		return subs[i].ID > subs[j].ID
	})
	return subs, nil
}

// OpenVotings mirrors the postgres implementation: votings without a deadline
// or with one in the future that have already started, newest first, codes
// breaking ties.
func (m *memStore) OpenVotings(_ context.Context) ([]store.ListedVoting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	out := []store.ListedVoting{}
	for _, code := range m.votingOrder {
		v := m.votings[code]
		if v.Deadline != nil && !v.Deadline.After(now) {
			continue
		}
		if !v.Started(now) {
			continue
		}
		out = append(out, store.ListedVoting{Code: v.Code, Title: v.Title, Deadline: v.Deadline})
	}
	sort.Slice(out, func(i, j int) bool {
		ci, cj := m.votings[out[i].Code].CreatedAt, m.votings[out[j].Code].CreatedAt
		if !ci.Equal(cj) {
			return ci.After(cj)
		}
		return out[i].Code > out[j].Code
	})
	return out, nil
}

// RecentVotings mirrors the postgres implementation: the votings whose
// deadline passed and that have started, most recently closed first (the
// deadline orders them).
func (m *memStore) RecentVotings(_ context.Context) ([]store.ListedVoting, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	out := []store.ListedVoting{}
	for _, code := range m.votingOrder {
		v := m.votings[code]
		if v.Deadline == nil || v.Deadline.After(now) || !v.Started(now) {
			continue
		}
		out = append(out, store.ListedVoting{Code: v.Code, Title: v.Title, Deadline: v.Deadline})
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := *out[i].Deadline, *out[j].Deadline
		if !di.Equal(dj) {
			return di.After(dj)
		}
		return out[i].Code > out[j].Code
	})
	return out, nil
}

func (m *memStore) ListSongs(_ context.Context, code string) ([]store.VotingSong, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]store.VotingSong, 0, len(m.catalogs[code]))
	for _, r := range m.catalogs[code] {
		out = append(out, m.resolveCatalogRow(r))
	}
	return out, nil
}

func (m *memStore) SongCatalogByKey(_ context.Context, votingKey string) ([]store.VotingSong, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.votings {
		if v.VotingKey == votingKey {
			out := make([]store.VotingSong, 0, len(m.catalogs[v.Code]))
			for _, r := range m.catalogs[v.Code] {
				out = append(out, m.resolveCatalogRow(r))
			}
			return out, nil
		}
	}
	return []store.VotingSong{}, nil
}

// VotingStats computes the per-song statistics in Go, mirroring the SQL
// aggregate in the postgres store.
func (m *memStore) VotingStats(_ context.Context, code string) ([]store.SongStats, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.votings[code]
	if !ok {
		return []store.SongStats{}, nil
	}
	type sums struct {
		total, rankedN, unrankedN, firstN int
		pointsSum, rankedPointsSum        int
		fromVoters                        int
		posSum, posN                      int
		max, min, best, worst             sql.NullInt64
		dist                              map[int]int
	}
	acc := map[string]*sums{}
	get := func(id string) *sums {
		s, ok := acc[id]
		if !ok {
			s = &sums{dist: map[int]int{}}
			acc[id] = s
		}
		return s
	}
	for _, it := range m.items {
		if it.VotingKey != v.VotingKey {
			continue
		}
		for _, vote := range m.songVotes[it.ID] {
			s := get(vote.VideoID)
			s.total++
			s.pointsSum += vote.Points
			if vote.Points > 0 {
				s.fromVoters++
			}
			s.dist[vote.Points]++
			if vote.Position != nil {
				s.rankedN++
				s.rankedPointsSum += vote.Points
				s.posSum += *vote.Position
				s.posN++
				p64, pos64 := int64(vote.Points), int64(*vote.Position)
				if !s.max.Valid || p64 > s.max.Int64 {
					s.max = sql.NullInt64{Int64: p64, Valid: true}
				}
				if !s.min.Valid || p64 < s.min.Int64 {
					s.min = sql.NullInt64{Int64: p64, Valid: true}
				}
				if !s.best.Valid || pos64 < s.best.Int64 {
					s.best = sql.NullInt64{Int64: pos64, Valid: true}
				}
				if !s.worst.Valid || pos64 > s.worst.Int64 {
					s.worst = sql.NullInt64{Int64: pos64, Valid: true}
				}
				if *vote.Position == 1 {
					s.firstN++
				}
			} else {
				s.unrankedN++
			}
		}
	}

	names := map[string]store.VotingSong{}
	for _, row := range m.catalogs[code] {
		song := m.resolveCatalogRow(row)
		names[song.VideoID] = song
	}
	stats := make([]store.SongStats, 0, len(m.catalogs[code]))
	for _, song := range names {
		s := acc[song.VideoID]
		st := store.SongStats{
			VideoID:       song.VideoID,
			Country:       song.Country,
			Year:          sql.NullInt64{Int64: int64(nullSongYear(song.Year)), Valid: song.Year != nil},
			Artist:        song.Artist,
			Title:         song.Title,
			MaxPoints:     sql.NullInt64{},
			MinPoints:     sql.NullInt64{},
			AvgPosition:   sql.NullFloat64{},
			BestPosition:  sql.NullInt64{},
			WorstPosition: sql.NullInt64{},
		}
		if s != nil {
			st.TotalPoints = s.pointsSum
			st.PointsFromVoters = s.fromVoters
			st.TimesRanked = s.rankedN
			st.TimesUnranked = s.unrankedN
			st.VotesTotal = s.total
			st.AvgPointsAll = float64(s.pointsSum) / float64(s.total)
			if s.rankedN > 0 {
				st.AvgPointsRanked = float64(s.rankedPointsSum) / float64(s.rankedN)
				st.AvgPosition = sql.NullFloat64{Float64: float64(s.posSum) / float64(s.posN), Valid: true}
			}
			st.MaxPoints = s.max
			st.MinPoints = s.min
			st.BestPosition = s.best
			st.WorstPosition = s.worst
			st.FirstPlaces = s.firstN
			for i, p := range store.DistPoints {
				st.Distribution[i] = s.dist[p]
			}
		}
		stats = append(stats, st)
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].TotalPoints != stats[j].TotalPoints {
			return stats[i].TotalPoints > stats[j].TotalPoints
		}
		if stats[i].PointsFromVoters != stats[j].PointsFromVoters {
			return stats[i].PointsFromVoters > stats[j].PointsFromVoters
		}
		if stats[i].MaxPoints != stats[j].MaxPoints {
			return stats[i].MaxPoints.Int64 > stats[j].MaxPoints.Int64
		}
		return stats[i].VideoID < stats[j].VideoID
	})
	return stats, nil
}

func nullSongYear(y *int) int {
	if y == nil {
		return 0
	}
	return *y
}

func filterString(in []string, drop string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != drop {
			out = append(out, s)
		}
	}
	return out
}

func newTestServer(cfg Config) (*httptest.Server, *memStore) {
	st := &memStore{
		votings:   map[string]store.Voting{},
		users:     map[string]*fakeUser{},
		songs:     map[int64]*fakeSongRecord{},
		songIndex: map[string]int64{},
		catalogs:  map[string][]fakeCatalogSong{},
		songVotes: map[int64][]fakeSongVote{},
	}
	if cfg.OEmbedBaseURL == "" {
		// Keep wizard tests hermetic: prefill lookups fail fast (connection
		// refused) instead of reaching the real YouTube from unit tests.
		cfg.OEmbedBaseURL = "http://127.0.0.1:1"
	}
	srv := New(st, cfg)
	ts := httptest.NewServer(srv.Handler())
	return ts, st
}

// key for a 3-song voting (sorted, unique, valid 11-char ids).
const testKey = "aaaaaaaaaaa,bbbbbbbbbbb,ccccccccccc"

const vKeyURL = "/api/votings/" + testKey + "/submissions"

func postJSON(t *testing.T, ts *httptest.Server, url, body string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://example.com") // browsers send this on cross-origin requests
	return doRequest(t, ts, req)
}

func get(t *testing.T, ts *httptest.Server, url string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, ts.URL+url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return doRequest(t, ts, req)
}

func doRequest(t *testing.T, ts *httptest.Server, req *http.Request) (int, string, http.Header) {
	t.Helper()
	client := ts.Client()
	// Do not follow redirects: the tests assert the 303 + Location itself.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

func TestCreateSubmissionHappyPath(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	body := `{
		"voter": "Alice",
		"ranked": [
			{"id": "ccccccccccc", "artist": "C Artist", "title": "C Song"},
			{"id": "aaaaaaaaaaa", "artist": "A Artist", "title": "A Song"}
		],
		"unranked": [{"id": "bbbbbbbbbbb", "artist": "B Artist", "title": "B Song"}]
	}`
	code, respBody, hdr := postJSON(t, ts, vKeyURL, body)
	if code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", code, respBody)
	}
	if got := hdr.Get("Content-Type"); !strings.Contains(got, "application/json") {
		t.Errorf("Content-Type = %q", got)
	}
	var created struct {
		ID       int64 `json:"id"`
		Received int   `json:"received"`
	}
	if err := json.Unmarshal([]byte(respBody), &created); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, respBody)
	}
	if created.ID != 1 || created.Received != 2 {
		t.Errorf("id=%d received=%d, want id=1 received=2", created.ID, created.Received)
	}

	// Verify the stored votes: 3 songs total, so positions 1..2 get 12 and 10.
	// The fake keeps no payload copy, exactly like the postgres store.
	subs, _ := st.ListSubmissions(context.Background(), testKey)
	if len(subs) != 1 {
		t.Fatalf("stored %d submissions, want 1", len(subs))
	}
	if got := subs[0].Voter; got != "Alice" {
		t.Errorf("stored voter = %q, want Alice", got)
	}
	votes := subs[0].Votes
	if len(votes) != 3 {
		t.Fatalf("stored %d votes, want 3: %+v", len(votes), votes)
	}
	if votes[0].VideoID != "ccccccccccc" || votes[0].Position == nil || *votes[0].Position != 1 || votes[0].Points != 12 {
		t.Errorf("ranked[0] mismatch: %+v", votes[0])
	}
	if votes[1].VideoID != "aaaaaaaaaaa" || votes[1].Position == nil || *votes[1].Position != 2 || votes[1].Points != 10 {
		t.Errorf("ranked[1] mismatch: %+v", votes[1])
	}
	if votes[2].VideoID != "bbbbbbbbbbb" || votes[2].Position != nil || votes[2].Points != 0 {
		t.Errorf("unranked vote mismatch: %+v", votes[2])
	}
}

func TestCreateSubmissionPointsOverTenSongs(t *testing.T) {
	// Build a 12-song voting key and rank all 12 songs.
	var ids []string
	for i := 0; i < 12; i++ {
		ids = append(ids, strings.Repeat(string(rune('a'+i)), 11))
	}
	key := strings.Join(ids, ",")
	body := `{"voter":"","ranked":[`
	for i, id := range ids {
		if i > 0 {
			body += ","
		}
		body += fmt.Sprintf(`{"id":%q,"artist":"A%d","title":"T%d"}`, id, i, i)
	}
	body += `],"unranked":[]}`

	ts, _ := newTestServer(Config{})
	defer ts.Close()

	code, respBody, _ := postJSON(t, ts, "/api/votings/"+key+"/submissions", body)
	if code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", code, respBody)
	}

	_, listBody, _ := get(t, ts, "/api/votings/"+key+"/submissions")
	var list struct {
		Submissions []struct {
			Ranked []voting.RankedSong `json:"ranked"`
		} `json:"submissions"`
	}
	if err := json.Unmarshal([]byte(listBody), &list); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	want := []int{12, 10, 8, 7, 6, 5, 4, 3, 2, 1, 0, 0}
	if len(list.Submissions) != 1 || len(list.Submissions[0].Ranked) != 12 {
		t.Fatalf("unexpected submissions: %s", listBody)
	}
	for i, rs := range list.Submissions[0].Ranked {
		if rs.Points != want[i] {
			t.Errorf("position %d: points = %d, want %d", i+1, rs.Points, want[i])
		}
	}
}

func TestCreateSubmissionErrors(t *testing.T) {
	tests := []struct {
		name string
		key  string
		body string
	}{
		{"malformed JSON", testKey, `{"ranked":`},
		{"ranked missing", testKey, `{"unranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}]}`},
		{"ranked empty", testKey, `{"ranked":[],"unranked":[]}`},
		{"unknown id", testKey, `{"ranked":[{"id":"ddddddddddd","artist":"","title":""}]}`},
		{"duplicate within ranked", testKey, `{"ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""},{"id":"aaaaaaaaaaa","artist":"","title":""}]}`},
		{"duplicate across ranked and unranked", testKey, `{"ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}]}`},
		{"bad id shape", testKey, `{"ranked":[{"id":"short","artist":"","title":""}]}`},
		{"voter too long", testKey, `{"voter":"` + strings.Repeat("x", 201) + `","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}]}`},
		{"artist too long", testKey, `{"ranked":[{"id":"aaaaaaaaaaa","artist":"` + strings.Repeat("x", 301) + `","title":""}]}`},
		{"title too long", testKey, `{"ranked":[{"id":"aaaaaaaaaaa","artist":"","title":"` + strings.Repeat("x", 301) + `"}]}`},
		{"invalid voting key", "not,a,validkey", `{"ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}]}`},
		{"unsorted voting key", "bbbbbbbbbbb,aaaaaaaaaaa", `{"ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}]}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts, st := newTestServer(Config{})
			defer ts.Close()
			code, respBody, _ := postJSON(t, ts, "/api/votings/"+tt.key+"/submissions", tt.body)
			if code != http.StatusBadRequest {
				t.Fatalf("status = %d, body = %s", code, respBody)
			}
			var e struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal([]byte(respBody), &e); err != nil || e.Error == "" {
				t.Errorf("expected {\"error\": ...} body, got %q", respBody)
			}
			if n, _ := st.ListSubmissions(context.Background(), testKey); len(n) != 0 {
				t.Errorf("invalid submission was stored")
			}
		})
	}
}

func TestListSubmissionsShape(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()

	postJSON(t, ts, vKeyURL,
		`{"voter":"Alice","ranked":[{"id":"aaaaaaaaaaa","artist":"A","title":"T"}],"unranked":[{"id":"bbbbbbbbbbb","artist":"B","title":"U"}]}`)
	postJSON(t, ts, vKeyURL,
		`{"voter":"","ranked":[{"id":"bbbbbbbbbbb","artist":"B2","title":"U2"}],"unranked":[]}`)

	code, body, _ := get(t, ts, vKeyURL)
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	if raw["votingKey"] != testKey {
		t.Errorf("votingKey = %v", raw["votingKey"])
	}
	subs, ok := raw["submissions"].([]any)
	if !ok || len(subs) != 2 {
		t.Fatalf("submissions = %v", raw["submissions"])
	}
	first := subs[0].(map[string]any)
	if first["id"].(float64) != 1 || first["voter"] != "Alice" {
		t.Errorf("first submission wrong: %v", first)
	}
	if _, err := time.Parse(time.RFC3339, first["createdAt"].(string)); err != nil {
		t.Errorf("createdAt not RFC3339: %v", first["createdAt"])
	}
	ranked := first["ranked"].([]any)
	if len(ranked) != 1 {
		t.Fatalf("ranked = %v", ranked)
	}
	rs := ranked[0].(map[string]any)
	if rs["id"] != "aaaaaaaaaaa" || rs["points"].(float64) != 12 {
		t.Errorf("ranked entry wrong: %v", rs)
	}
	// This key belongs to no managed voting, so no catalog row names the
	// song: the entry carries empty names (the label falls back to the id).
	// The submitted artist/title are never echoed back — they are not stored.
	if rs["artist"] != "" || rs["title"] != "" || rs["country"] != "" || rs["year"] != nil {
		t.Errorf("catalog-less ranked entry should carry no names: %v", rs)
	}
	unranked := first["unranked"].([]any)
	if len(unranked) != 1 {
		t.Fatalf("unranked = %v", unranked)
	}
	if _, has := unranked[0].(map[string]any)["points"]; has {
		t.Errorf("unranked entry must not have points: %v", unranked[0])
	}
}

func TestTotalsAggregationAndOrder(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// A managed voting names two of the songs; the third is named by the
	// first submission that mentions it (the store never overwrites names).
	songs := []store.NewSong{
		{VideoID: "aaaaaaaaaaa", Country: "Armenia", Year: 2014, Artist: "A", Title: "Ta"},
		{VideoID: "bbbbbbbbbbb", Country: "Polska", Year: 2025, Artist: "B", Title: "Tb"},
		{VideoID: "ccccccccccc"},
	}
	created, err := st.CreateVotingWithSongs(context.Background(), "Finał", songs, "", nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	// Alice: a > b (12 + 10), c unranked.
	postJSON(t, ts, vKeyURL,
		`{"voter":"Alice","code":"`+created.Code+`","ranked":[{"id":"aaaaaaaaaaa","artist":"A-old","title":"Ta-old"},{"id":"bbbbbbbbbbb","artist":"B-new","title":"Tb-new"}],"unranked":[{"id":"ccccccccccc","artist":"C","title":"Tc"}]}`)
	// Bob: b > c (12 + 10), a unranked. The names he sends never replace
	// the catalog's.
	postJSON(t, ts, vKeyURL,
		`{"voter":"Bob","code":"`+created.Code+`","ranked":[{"id":"bbbbbbbbbbb","artist":"B-newer","title":"Tb-newer"},{"id":"ccccccccccc","artist":"C","title":"Tc"}],"unranked":[{"id":"aaaaaaaaaaa","artist":"A-new","title":"Ta-new"}]}`)

	code, body, _ := get(t, ts, "/api/votings/"+testKey+"/totals")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var totals struct {
		Totals []struct {
			ID      string `json:"id"`
			Artist  string `json:"artist"`
			Title   string `json:"title"`
			Country string `json:"country"`
			Points  int    `json:"points"`
		} `json:"totals"`
	}
	if err := json.Unmarshal([]byte(body), &totals); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	want := []struct {
		id      string
		artist  string
		title   string
		country string
		points  int
	}{
		{"bbbbbbbbbbb", "B", "Tb", "Polska", 22},
		{"aaaaaaaaaaa", "A", "Ta", "Armenia", 12},
		{"ccccccccccc", "C", "Tc", "", 10},
	}
	if len(totals.Totals) != len(want) {
		t.Fatalf("totals = %+v", totals.Totals)
	}
	for i, w := range want {
		got := totals.Totals[i]
		if got.ID != w.id || got.Artist != w.artist || got.Title != w.title ||
			got.Country != w.country || got.Points != w.points {
			t.Errorf("totals[%d] = %+v, want %+v", i, got, w)
		}
	}
}

func TestTotalsTieSortedByID(t *testing.T) {
	ts, _ := newTestServer(Config{})
	defer ts.Close()
	// Two voters, one ranking each (a repeated voter name would replace the
	// earlier vote — see TestResubmissionReplacesTheVotersVote), so both songs
	// earn equal totals.
	postJSON(t, ts, vKeyURL,
		`{"voter":"Ala","ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""},{"id":"bbbbbbbbbbb","artist":"","title":""}],"unranked":[]}`)
	postJSON(t, ts, vKeyURL,
		`{"voter":"Bob","ranked":[{"id":"bbbbbbbbbbb","artist":"","title":""},{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)

	// Both songs end with 12+10=22: order must fall back to id ascending.
	_, body, _ := get(t, ts, "/api/votings/"+testKey+"/totals")
	var totals struct {
		Totals []struct {
			ID     string `json:"id"`
			Points int    `json:"points"`
		} `json:"totals"`
	}
	if err := json.Unmarshal([]byte(body), &totals); err != nil {
		t.Fatalf("bad JSON: %v", err)
	}
	if len(totals.Totals) != 2 {
		t.Fatalf("totals = %+v", totals.Totals)
	}
	if totals.Totals[0].ID != "aaaaaaaaaaa" || totals.Totals[1].ID != "bbbbbbbbbbb" {
		t.Errorf("tie order wrong: %+v", totals.Totals)
	}
	if totals.Totals[0].Points != 22 || totals.Totals[1].Points != 22 {
		t.Errorf("tie points wrong: %+v", totals.Totals)
	}
}

func TestHealthz(t *testing.T) {
	// Without a release version baked in, the endpoint reports "dev".
	ts, _ := newTestServer(Config{})
	defer ts.Close()
	code, body, hdr := get(t, ts, "/healthz")
	if code != http.StatusOK {
		t.Fatalf("healthz: code=%d body=%q", code, body)
	}
	if ct := hdr.Get("Content-Type"); ct != "application/json" {
		t.Errorf("healthz Content-Type = %q, want application/json", ct)
	}
	var health struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(body), &health); err != nil {
		t.Fatalf("healthz body %q is not JSON: %v", body, err)
	}
	if health.Status != "ok" {
		t.Errorf("healthz status = %q, want ok", health.Status)
	}
	if health.Version != "dev" {
		t.Errorf("healthz version = %q, want dev (no -X main.version)", health.Version)
	}
}

func TestHealthzReportsVersion(t *testing.T) {
	ts, _ := newTestServer(Config{Version: "0.1.0"})
	defer ts.Close()
	code, body, _ := get(t, ts, "/healthz")
	if code != http.StatusOK {
		t.Fatalf("healthz: code=%d body=%q", code, body)
	}
	if want := `{"status":"ok","version":"0.1.0"}`; strings.TrimSpace(body) != want {
		t.Errorf("healthz body = %q, want %q", body, want)
	}
}

func TestCORS(t *testing.T) {
	// Disabled (no ALLOWED_ORIGINS): no CORS headers, OPTIONS falls through.
	ts, _ := newTestServer(Config{})
	defer ts.Close()
	req, _ := http.NewRequest(http.MethodOptions, ts.URL+vKeyURL, nil)
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("CORS header present while disabled: %q", got)
	}

	// Enabled with a specific origin.
	ts2, _ := newTestServer(Config{AllowedOrigins: []string{"https://example.com", "http://localhost:3000"}})
	defer ts2.Close()
	req, _ = http.NewRequest(http.MethodOptions, ts2.URL+vKeyURL, nil)
	req.Header.Set("Origin", "https://example.com")
	req.Header.Set("Access-Control-Request-Method", "POST")
	resp, err = ts2.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("preflight status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "https://example.com" {
		t.Errorf("Access-Control-Allow-Origin = %q", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Methods"); got != "POST, GET, OPTIONS" {
		t.Errorf("Access-Control-Allow-Methods = %q", got)
	}
	if got := resp.Header.Get("Access-Control-Allow-Headers"); got != "Content-Type" {
		t.Errorf("Access-Control-Allow-Headers = %q", got)
	}

	// A normal POST also carries the header.
	code, _, hdr := postJSON(t, ts2, vKeyURL,
		`{"ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)
	if code != http.StatusCreated {
		t.Fatalf("status = %d", code)
	}
	if got := hdr.Get("Access-Control-Allow-Origin"); got != "https://example.com" {
		t.Errorf("POST Access-Control-Allow-Origin = %q", got)
	}

	// Wildcard origin.
	ts3, _ := newTestServer(Config{AllowedOrigins: []string{"*"}})
	defer ts3.Close()
	code, _, hdr = postJSON(t, ts3, vKeyURL,
		`{"ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)
	if code != http.StatusCreated {
		t.Fatalf("status = %d", code)
	}
	if got := hdr.Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("wildcard Access-Control-Allow-Origin = %q", got)
	}
}

func TestParseOrigins(t *testing.T) {
	if got := ParseOrigins(""); got != nil {
		t.Errorf("empty value: %v", got)
	}
	if got := ParseOrigins("   "); got != nil {
		t.Errorf("blank value: %v", got)
	}
	got := ParseOrigins(" https://a.example , http://localhost:3000 ,")
	want := []string{"https://a.example", "http://localhost:3000"}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("got %v, want %v", got, want)
	}
}

// --- dashboard ---------------------------------------------------------------

func TestListVotingsOrdering(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	keyZZZ := "zzzzzzzzzzz"             // first submission earlier...
	keyAAA := "aaaaaaaaaaa,bbbbbbbbbbb" // ...but sorts first lexicographically
	postJSON(t, ts, "/api/votings/"+keyZZZ+"/submissions",
		`{"voter":"Ala","ranked":[{"id":"zzzzzzzzzzz","artist":"","title":""}],"unranked":[]}`)
	postJSON(t, ts, "/api/votings/"+keyAAA+"/submissions",
		`{"ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[{"id":"bbbbbbbbbbb","artist":"","title":""}]}`)
	// A second voter on the same key: the same name would replace Ala's vote.
	postJSON(t, ts, "/api/votings/"+keyZZZ+"/submissions",
		`{"voter":"Bob","ranked":[{"id":"zzzzzzzzzzz","artist":"","title":""}],"unranked":[]}`)

	votings, err := st.ListVotings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(votings) != 2 {
		t.Fatalf("votings = %+v", votings)
	}
	if votings[0].VotingKey != keyZZZ || votings[0].Submissions != 2 {
		t.Errorf("votings[0] = %+v, want %s with 2 submissions", votings[0], keyZZZ)
	}
	if votings[1].VotingKey != keyAAA || votings[1].Submissions != 1 {
		t.Errorf("votings[1] = %+v, want %s with 1 submission", votings[1], keyAAA)
	}

	// Tie on first-submission time: fall back to voting_key ascending.
	tieTime := time.Date(2025, 5, 17, 21, 0, 0, 0, time.UTC)
	st.mu.Lock()
	st.items = nil
	st.nextID = 0
	st.timeFn = func(int64) time.Time { return tieTime }
	st.mu.Unlock()
	postJSON(t, ts, "/api/votings/ccccccccccc/submissions",
		`{"ranked":[{"id":"ccccccccccc","artist":"","title":""}],"unranked":[]}`)
	postJSON(t, ts, "/api/votings/aaaaaaaaaaa/submissions",
		`{"ranked":[{"id":"aaaaaaaaaaa","artist":"","title":""}],"unranked":[]}`)

	votings, err = st.ListVotings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(votings) != 2 {
		t.Fatalf("tie votings = %+v", votings)
	}
	if votings[0].VotingKey != "aaaaaaaaaaa" || votings[1].VotingKey != "ccccccccccc" {
		t.Errorf("tie order = %v then %v", votings[0].VotingKey, votings[1].VotingKey)
	}
}

// TestOpenVotingsList covers the public home-page list: open votings only,
// no deadline or one in the future, newest first, and a JSON shape the SPA
// can rely on.
func TestOpenVotingsList(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// Empty store: an empty list, never an error.
	code, body, _ := get(t, ts, "/api/votings/open")
	if code != http.StatusOK {
		t.Fatalf("empty status = %d, body = %s", code, body)
	}
	var empty struct {
		Votings []struct{} `json:"votings"`
	}
	if err := json.Unmarshal([]byte(body), &empty); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if empty.Votings == nil || len(empty.Votings) != 0 {
		t.Errorf("empty list = %s, want []", body)
	}

	// One voting without a deadline, one open in the future, one expired.
	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(24 * time.Hour)
	noDeadline, err := st.CreateVotingWithSongs(context.Background(), "Bez terminu",
		[]store.NewSong{{VideoID: "aaaaaaaaaaa"}}, "1234", nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	openOne, err := st.CreateVotingWithSongs(context.Background(), "Otwarte",
		[]store.NewSong{{VideoID: "bbbbbbbbbbb"}}, "1234", &future, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	expired, err := st.CreateVotingWithSongs(context.Background(), "Zamknięte",
		[]store.NewSong{{VideoID: "ccccccccccc"}}, "1234", &past, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	code, body, _ = get(t, ts, "/api/votings/open")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var list struct {
		Votings []struct {
			Code     string  `json:"code"`
			Title    string  `json:"title"`
			Deadline *string `json:"deadline"`
		} `json:"votings"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if len(list.Votings) != 2 {
		t.Fatalf("votings = %s, want the two open ones", body)
	}
	// Newest first: the deadline-bearing voting was created last.
	if list.Votings[0].Code != openOne.Code || list.Votings[0].Title != "Otwarte" {
		t.Errorf("first = %+v, want %q/Otwarte", list.Votings[0], openOne.Code)
	}
	if list.Votings[1].Code != noDeadline.Code || list.Votings[1].Deadline != nil {
		t.Errorf("second = %+v, want %q with a null deadline", list.Votings[1], noDeadline.Code)
	}
	for _, v := range list.Votings {
		if v.Code == expired.Code {
			t.Errorf("expired voting %q is listed", expired.Code)
		}
	}
	// The deadline travels as RFC3339, the way the SPA parses it.
	if list.Votings[0].Deadline == nil {
		t.Fatalf("missing deadline on %+v", list.Votings[0])
	}
	parsed, err := time.Parse(time.RFC3339, *list.Votings[0].Deadline)
	if err != nil {
		t.Fatalf("deadline not RFC3339: %q", *list.Votings[0].Deadline)
	}
	if !parsed.After(time.Now()) {
		t.Errorf("listed deadline %v is not in the future", parsed)
	}
	// No PIN, no video list, no vote data leak into the public payload.
	for _, field := range []string{"pinHash", "pin_hash", "videoIds", "votingKey"} {
		if strings.Contains(body, field) {
			t.Errorf("public list leaks %q: %s", field, body)
		}
	}
}

// TestRecentVotingsList covers the closed half of the home-page lists: the
// expired votings appear there (and never in the open list), ordered by the
// deadline that closed them, in the same JSON shape as /api/votings/open.
func TestRecentVotingsList(t *testing.T) {
	ts, st := newTestServer(Config{})
	defer ts.Close()

	// Empty store: an empty list, never an error.
	code, body, _ := get(t, ts, "/api/votings/recent")
	if code != http.StatusOK {
		t.Fatalf("empty status = %d, body = %s", code, body)
	}
	var empty struct {
		Votings []struct{} `json:"votings"`
	}
	if err := json.Unmarshal([]byte(body), &empty); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if empty.Votings == nil || len(empty.Votings) != 0 {
		t.Errorf("empty list = %s, want []", body)
	}

	now := time.Now()
	closedEarlier := now.Add(-48 * time.Hour)
	closedLatest := now.Add(-1 * time.Hour)
	openOne := now.Add(24 * time.Hour)
	mk := func(title, videoID string, deadline *time.Time) store.Voting {
		t.Helper()
		v, err := st.CreateVotingWithSongs(context.Background(), title,
			[]store.NewSong{{VideoID: videoID}}, "1234", deadline, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	older := mk("Zamknięte wcześniej", "aaaaaaaaaaa", &closedEarlier)
	newer := mk("Zamknięte później", "bbbbbbbbbbb", &closedLatest)
	open := mk("Wciąż otwarte", "ccccccccccc", &openOne)
	noDeadline := mk("Bez terminu", "ddddddddddd", nil)

	// The closed list: both expired votings, most recently closed first.
	code, body, _ = get(t, ts, "/api/votings/recent")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var recent struct {
		Votings []struct {
			Code     string  `json:"code"`
			Title    string  `json:"title"`
			Deadline *string `json:"deadline"`
		} `json:"votings"`
	}
	if err := json.Unmarshal([]byte(body), &recent); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, body)
	}
	if len(recent.Votings) != 2 {
		t.Fatalf("recent = %s, want the two closed votings", body)
	}
	if recent.Votings[0].Code != newer.Code || recent.Votings[0].Title != "Zamknięte później" {
		t.Errorf("first = %+v, want %q (most recently closed)", recent.Votings[0], newer.Code)
	}
	if recent.Votings[1].Code != older.Code {
		t.Errorf("second = %+v, want %q", recent.Votings[1], older.Code)
	}
	for _, v := range recent.Votings {
		if v.Code == open.Code || v.Code == noDeadline.Code {
			t.Errorf("open voting %q is listed as closed", v.Code)
		}
		if v.Deadline == nil {
			t.Fatalf("closed voting without a deadline: %+v", v)
		}
		parsed, err := time.Parse(time.RFC3339, *v.Deadline)
		if err != nil {
			t.Fatalf("deadline not RFC3339: %q", *v.Deadline)
		}
		if !parsed.Before(time.Now()) {
			t.Errorf("closed voting has a future deadline: %v", parsed)
		}
	}

	// The open list still excludes them (the two endpoints are disjoint).
	_, openBody, _ := get(t, ts, "/api/votings/open")
	var openList struct {
		Votings []struct {
			Code string `json:"code"`
		} `json:"votings"`
	}
	if err := json.Unmarshal([]byte(openBody), &openList); err != nil {
		t.Fatalf("bad JSON: %v (%s)", err, openBody)
	}
	for _, v := range openList.Votings {
		if v.Code == older.Code || v.Code == newer.Code {
			t.Errorf("closed voting %q appears in /api/votings/open", v.Code)
		}
	}
	if len(openList.Votings) != 2 {
		t.Errorf("open list = %s, want the two open votings", openBody)
	}
	// Same JSON shape and no leaked PIN/video data as the open list.
	for _, field := range []string{"pinHash", "pin_hash", "videoIds", "votingKey"} {
		if strings.Contains(body, field) {
			t.Errorf("public list leaks %q: %s", field, body)
		}
	}
}

// TestStaticCacheRevalidation covers the stale-page bug: the SPA's entry HTML
// and its JS/CSS must be revalidated on every load, while other static files
// keep the default caching. Route handlers (/healthz, the API, /v/{code})
// never go through the static handler, so they stay untouched.
func TestStaticCacheRevalidation(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"index.html", "js", "css"} {
		path := filepath.Join(dir, name)
		if name == "index.html" {
			if err := os.WriteFile(path, []byte("<!doctype html><title>Easy Voting</title>"), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(dir, "js", "app.js"):      "console.log('app');",
		filepath.Join(dir, "css", "styles.css"): "body { color: red; }",
		filepath.Join(dir, "logo.svg"):          "<svg/>",
		filepath.Join(dir, "robots.txt"):        "User-agent: *",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ts, _ := newTestServer(Config{StaticDir: dir})
	defer ts.Close()

	// "/index.html" answers a 301 to the canonical "/" (http.FileServer
	// behaviour); the header is set either way.
	cached := []string{"/", "/js/app.js", "/css/styles.css"}
	for _, path := range cached {
		code, body, hdr := get(t, ts, path)
		if code != http.StatusOK {
			t.Errorf("%s: status = %d", path, code)
			continue
		}
		if got := hdr.Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control = %q, want no-cache", path, got)
		}
		if hdr.Get("Last-Modified") == "" {
			t.Errorf("%s: missing Last-Modified, so revalidation cannot answer 304", path)
		}
		if body == "" {
			t.Errorf("%s: empty body", path)
		}
	}

	code, _, hdr := get(t, ts, "/index.html")
	if code != http.StatusMovedPermanently {
		t.Errorf("/index.html: status = %d, want the canonical 301", code)
	}
	if got := hdr.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("/index.html: Cache-Control = %q, want no-cache", got)
	}

	// Everything else in the directory keeps the default caching.
	for _, path := range []string{"/logo.svg", "/robots.txt"} {
		code, _, hdr := get(t, ts, path)
		if code != http.StatusOK {
			t.Errorf("%s: status = %d", path, code)
			continue
		}
		if got := hdr.Get("Cache-Control"); got != "" {
			t.Errorf("%s: Cache-Control = %q, want it unset", path, got)
		}
	}

	// A conditional request revalidates instead of re-downloading.
	_, _, hdr = get(t, ts, "/js/app.js")
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/js/app.js", nil)
	req.Header.Set("If-Modified-Since", hdr.Get("Last-Modified"))
	code, body, _ := doRequest(t, ts, req)
	if code != http.StatusNotModified {
		t.Errorf("conditional GET = %d, want 304", code)
	}
	if body != "" {
		t.Errorf("304 carried a body: %q", body)
	}

	// The app's own routes are unaffected.
	if code, _, _ := get(t, ts, "/healthz"); code != http.StatusOK {
		t.Errorf("healthz = %d", code)
	}
	if code, _, _ := get(t, ts, "/v/unknown1"); code != http.StatusNotFound {
		t.Errorf("short link = %d", code)
	}
}
