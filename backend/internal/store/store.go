// Package store defines the persistence layer for voting submissions.
// Handlers depend only on the Store interface so they can be tested with
// an in-memory fake; the PostgreSQL implementation lives in postgres.go.
package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"easy-voting/backend/internal/voting"
)

// ErrNotFound is returned by GetVoting/GetUserAuth when no row matches.
var ErrNotFound = errors.New("not found")

// ErrInvalidPin is returned by CreateSubmission when a known username sent
// the wrong PIN; the submission is not stored.
var ErrInvalidPin = errors.New("invalid pin")

// ErrESCDuplicate is returned by UpdateESCEntry when the edit would make two
// entries share the catalog's identity key (year, country_code, performer,
// song): the rename collides with another entry instead of creating one.
var ErrESCDuplicate = errors.New("esc entry already exists")

// Account identifies a logged-in voter on a submission. The store verifies
// the PIN (creating the user on first use) inside the submission
// transaction.
type Account struct {
	Username string
	Pin      string // plaintext; hashed by the store
	// DisplayName is the name stored when this call creates the account
	// (the registration form's optional "Imię/pseudonim"). It is ignored for
	// an account that already exists: a later vote's voter name never
	// renames anyone.
	DisplayName string
}

// UserAuth is the data needed to authenticate a user (GET /me).
type UserAuth struct {
	Username    string
	PinHash     string
	DisplayName string
}

// UserSubmission is one of a user's submissions, with the managed voting's
// short code and title when the submission is linked to one.
type UserSubmission struct {
	ID          int64
	CreatedAt   time.Time
	VotingKey   string
	VotingCode  string // "" when the submission has no managed voting
	VotingTitle string // "" when the submission has no managed voting
	Voter       string
	Votes       []SongVote
}

// SongVote is one normalized song_votes row together with the song's own
// names, resolved from the voting's catalog (voting_songs joined with the
// canonical songs record). Names stay empty for videos the catalog does not
// know; callers render those as the video id.
type SongVote struct {
	VideoID  string
	Position *int // nil = the voter left the song unranked (0 points)
	Points   int
	Country  string
	Year     *int
	Artist   string
	Title    string
}

// DistPoints is the points column order of SongStats.Distribution.
var DistPoints = [11]int{12, 10, 8, 7, 6, 5, 4, 3, 2, 1, 0}

// SongStats aggregates one song's performance in a managed voting.
// Null fields mean "no ranked votes for this song".
type SongStats struct {
	VideoID     string
	Country     string
	Year        sql.NullInt64
	Artist      string
	Title       string
	TotalPoints int
	// PointsFromVoters counts the submissions that gave the song at least one
	// point (points > 0). It is the standings' tie-break: on equal totals the
	// song more people scored comes first.
	PointsFromVoters int
	TimesRanked      int
	TimesUnranked    int
	VotesTotal       int
	AvgPointsAll     float64 // over all votes; unranked counts 0
	AvgPointsRanked  float64
	MaxPoints        sql.NullInt64 // among ranked
	MinPoints        sql.NullInt64 // among ranked
	AvgPosition      sql.NullFloat64
	BestPosition     sql.NullInt64
	WorstPosition    sql.NullInt64
	FirstPlaces      int
	Distribution     [11]int // counts aligned with DistPoints
}

// StoredSubmission is what CreateSubmission wrote: the new row's id and
// timestamp, and whether it replaced an earlier submission of the same voter
// for that voting (the "newest wins" rule).
type StoredSubmission struct {
	ID        int64
	CreatedAt time.Time
	Replaced  bool
}

// Submission is one stored voting submission: who voted and the normalized
// song_votes rows, with the catalog names already resolved.
type Submission struct {
	ID        int64
	VotingKey string
	UserID    string // username the submission is linked to ("" = anonymous)
	Voter     string
	CreatedAt time.Time
	Votes     []SongVote
}

// ListedVoting is one voting as the public home-page lists show it: the short
// code, the title and the deadline. OpenVotings returns entries whose deadline
// may be nil ("no deadline", always open); RecentVotings returns closed ones,
// whose deadline is always set.
type ListedVoting struct {
	Code     string
	Title    string
	Deadline *time.Time
}

// CreatedVoting is one voting of a user's "Utworzone głosowania" list: the
// short link, the title, and the two dates that decide its status (a voting
// that has not started yet, one that is running and one that closed). The
// deadline is nil when the voting never closes.
type CreatedVoting struct {
	Code     string
	Title    string
	StartsAt time.Time
	Deadline *time.Time
}

// VotingSummary names a voting that has at least one submission.
type VotingSummary struct {
	VotingKey   string
	Submissions int
}

// Voting is a managed voting created through the wizard: a short link plus
// its ordered video list, the stats-panel PIN hash, an optional deadline and
// the moment it opens for votes.
type Voting struct {
	Code      string
	Title     string
	VideoIDs  string // ordered, comma-joined, unique
	VotingKey string // sorted, comma-joined (canonical)
	PinHash   string // bcrypt of the stats-panel PIN; "" = no panel
	Deadline  *time.Time
	// StartsAt is when the voting opens for votes. Until then only its
	// creator and its stats panel can reach it.
	StartsAt time.Time
	// CreatedBy is the username of the account that created the voting; ""
	// for the ownerless votings made before start dates existed.
	CreatedBy string
	CreatedAt time.Time
}

// Started reports whether the voting already accepts votes: its start date is
// in the past (a voting created with "start now" starts immediately).
func (v Voting) Started(now time.Time) bool {
	return !v.StartsAt.After(now)
}

// VotingSong is one row of a voting's song catalog.
type VotingSong struct {
	VideoID  string
	Position int
	Country  string
	Year     *int // nil = unknown
	Artist   string
	Title    string
}

// NewSong is one song of a voting being created, with the normalized
// record parsed from its "Filmy" line (country/year/artist/title may all
// be empty).
type NewSong struct {
	VideoID string
	Country string
	Year    int // 0 = unknown
	Artist  string
	Title   string
}

// Store persists and reads voting submissions, oldest first.
type Store interface {
	// CreateSubmission stores one submission (its song_votes rows, never a
	// copy of the whole ranking) and returns the new row. Only the newest
	// submission of a voter counts: the previous one for the same voting is
	// replaced in the same transaction — an anonymous submission replaces the
	// anonymous rows of its voter name, an account submission replaces that
	// account's rows (see the store implementation for the exact rule).
	// code, when non-empty and matching a managed voting with the same voting
	// key, is recorded on the row. acct, when non-nil, links the submission
	// to a user account: the PIN is verified (user created on first use)
	// inside the transaction and ErrInvalidPin is returned on mismatch.
	CreateSubmission(ctx context.Context, votingKey, code string, acct *Account, sub voting.Submission) (StoredSubmission, error)
	// ListSubmissions returns all submissions for a voting key, oldest
	// first, each with its votes read from song_votes.
	ListSubmissions(ctx context.Context, votingKey string) ([]Submission, error)
	// VoterSubmissions returns the newest submissions of one voter for a
	// voting key (at most limit), plus the total matching count.
	VoterSubmissions(ctx context.Context, votingKey, voter string, limit int) ([]Submission, int, error)
	// ListVotings returns all voting keys with at least one submission,
	// ordered by the time of the first submission, then by voting key.
	ListVotings(ctx context.Context) ([]VotingSummary, error)
	// CreateVoting stores a new managed voting with a freshly generated
	// short code and its song catalog, and returns it.
	CreateVoting(ctx context.Context, title, videoIDs string, deadline *time.Time) (Voting, error)
	// CreateVotingWithSongs stores a new managed voting with its song
	// catalog, including the normalized records (country/year/artist/
	// title) parsed from the "Filmy" lines, the stats-panel PIN hash, and
	// the start date (nil = it starts now). createdBy names the account
	// that created the voting ("" = none); the account must already exist
	// (see EnsureUser).
	CreateVotingWithSongs(ctx context.Context, title string, songs []NewSong, pinHash string, deadline *time.Time, startsAt *time.Time, createdBy string) (Voting, error)
	// GetVoting returns the voting with the given short code, or
	// ErrNotFound.
	GetVoting(ctx context.Context, code string) (Voting, error)
	// VotingByKey returns the managed voting with the given canonical
	// voting key, or ErrNotFound when no managed voting has it (legacy ?v=
	// links name a key that was never created through the wizard).
	VotingByKey(ctx context.Context, votingKey string) (Voting, error)
	// ListAllVotings returns every managed voting, oldest first.
	ListAllVotings(ctx context.Context) ([]Voting, error)
	// OpenVotings returns the votings still accepting votes (no deadline, or
	// a deadline in the future) that have already started, newest first. It
	// is the public list the SPA home page shows, so it carries no PIN and
	// no vote data; a voting scheduled for later is left out.
	OpenVotings(ctx context.Context) ([]ListedVoting, error)
	// RecentVotings is the closed half of that list: votings whose deadline
	// has passed, the most recently closed first.
	RecentVotings(ctx context.Context) ([]ListedVoting, error)
	// ListUserCreatedVotings returns every managed voting the user created,
	// whatever its status, newest first. It is what the personal dashboard
	// lists next to the user's own votes.
	ListUserCreatedVotings(ctx context.Context, username string) ([]CreatedVoting, error)
	// ListSongs returns a voting's song catalog (artist/title may be
	// empty until known; country/year from the structured line).
	ListSongs(ctx context.Context, code string) ([]VotingSong, error)
	// SongCatalogByKey returns the catalog rows of the managed voting with
	// the given canonical voting key (empty when there is none).
	SongCatalogByKey(ctx context.Context, votingKey string) ([]VotingSong, error)
	// DeleteVoting removes a managed voting (never its submissions).
	DeleteVoting(ctx context.Context, code string) error
	// DeleteSubmission removes one submission of the voting with the given
	// code, together with its song_votes (they cascade), and nothing else of
	// that voting. When the removed vote was linked to an account that has no
	// submission left in any voting, that account is deleted in the same
	// transaction. It reports false when no submission with that id belongs
	// to the voting, so the panel can answer 404 for a foreign id.
	DeleteSubmission(ctx context.Context, votingCode string, submissionID int64) (bool, error)
	// SetVotingDeadline changes one voting's deadline and nothing else (a
	// dedicated UPDATE of the deadline column): nil clears it, any other
	// value opens or closes the voting relative to now. ErrNotFound when no
	// voting carries the code.
	SetVotingDeadline(ctx context.Context, code string, deadline *time.Time) error
	// SetVotingStart changes one voting's start date and nothing else (a
	// dedicated UPDATE of the starts_at column). starts_at is never NULL:
	// "start now" is expressed by passing the current time. ErrNotFound when
	// no voting carries the code.
	SetVotingStart(ctx context.Context, code string, startsAt time.Time) error
	// VotingStats returns per-song statistics for a managed voting, ordered
	// by total points desc, then by the number of voters that gave the song
	// points desc, then by the song's highest single score desc, then video
	// id asc. Songs of the catalog that never received a vote appear with
	// zeros.
	VotingStats(ctx context.Context, code string) ([]SongStats, error)
	// GetUserAuth returns the auth data of a user, or ErrNotFound.
	GetUserAuth(ctx context.Context, username string) (UserAuth, error)
	// EnsureUser creates the account on first use (hashing acct.Pin) and
	// verifies its PIN afterwards: ErrInvalidPin when the username exists
	// with a different PIN. It is the wizard's creator field, which must
	// leave a real account behind before the voting can name it.
	EnsureUser(ctx context.Context, acct Account) error
	// ListUserSubmissions returns all submissions linked to a user,
	// newest first, with the managed voting's short code and title when
	// linked.
	ListUserSubmissions(ctx context.Context, username string) ([]UserSubmission, error)
}

// ESCEntry is one Eurovision contest entry as returned by search/browse.
// Nullable fields are nil when the dataset has no value for them: 1956 had
// two entries per country (no final place), the 2020 edition was cancelled
// (no results at all) and tele/jury splits exist only for 2016+ finals.
type ESCEntry struct {
	Year            int
	CountryCode     string // dataset id ('pl'); 'wld' = Rest of the World
	NameEN          string
	NamePL          string
	Performer       string
	Song            string
	PlaceContest    *int
	PlaceFinal      *int
	PointsFinal     *int
	PointsTeleFinal *int
	PointsJuryFinal *int
	SFNum           *int // 0 = single semi-final (2004-2007), 1/2 = SF1/SF2
	PlaceSF         *int
	PointsSF        *int
	RunningFinal    *int   // slot in the final's running order; nil = unknown
	YouTubeURL      string // "" when the dataset has no link
	HasYouTube      bool
}

// ESCEntryUpdate is one admin edit of a catalog entry: the new values plus the
// entry's identity as the database has it now. OldPerformer and OldSong are
// part of that identity (esc_entries has no stable public id), so they travel
// with the edit even when the rename changes them.
type ESCEntryUpdate struct {
	Year         int
	CountryCode  string
	OldPerformer string
	OldSong      string
	Performer    string
	Song         string
	// YouTubeURL is the link to store; "" clears it (the column goes NULL).
	YouTubeURL string
}

// ESCContestYear is one edition row of the /esc year index.
type ESCContestYear struct {
	Year        int
	HostCountry string // country code, "" when unknown
	HostCity    string // "" when unknown
	EntryCount  int
}

// ESCCountry is one country as the browse pages render it.
type ESCCountry struct {
	Code   string
	NameEN string
	NamePL string
}

// ESCStore reads the imported Eurovision reference data. It is separate
// from Store so the voting fakes stay untouched.
type ESCStore interface {
	// ESCSearch returns entries that match every one of tokens (already
	// folded/lowercased by the caller; none = match all) across all
	// editions when year is nil, else in that edition only. Ordered by
	// year desc, then final place, then contest place, then performer.
	// A query the strict substring match cannot answer is retried with
	// trigram word similarity before the empty result is returned.
	ESCSearch(ctx context.Context, year *int, tokens []string, limit int) ([]ESCEntry, error)
	// ESCContestYears returns every edition, newest first.
	ESCContestYears(ctx context.Context) ([]ESCContestYear, error)
	// ESCYear returns one edition's entries, finalists first.
	ESCYear(ctx context.Context, year int) ([]ESCEntry, error)
	// ESCCountries returns every known country with its English and Polish
	// name, ordered by the Polish name. The browse pages use it to render
	// an edition's host country in Polish.
	ESCCountries(ctx context.Context) ([]ESCCountry, error)
	// ESCCountryAverages returns, per country, the average points of its
	// final entries over the window editions before the given year, and how
	// many such finals it has (2020 and semi-only entries never carry final
	// points). The year page draws it over the current edition's points and
	// lets the reader pick how wide the window is.
	ESCCountryAverages(ctx context.Context, year, window int) ([]ESCCountryAverage, error)
	// ESCCountryVotes returns every vote the given country received in the
	// given edition, all rounds at once, in query order (round, then points
	// desc, then voter). The year page's vote pie groups them by round.
	ESCCountryVotes(ctx context.Context, year int, countryCode string) ([]ESCCountryVote, error)
	// ESCCountryEntries returns one country's whole contest history, oldest
	// edition first. A code without entries yields an empty slice, not an
	// error: the /esc/country page still exists for it (see ESCCountries).
	ESCCountryEntries(ctx context.Context, countryCode string) ([]ESCEntry, error)
	// ESCCountryReceived returns, per voting country, the average points it
	// gave the given country across all rounds, best average first. Empty for
	// a country nobody ever voted for.
	ESCCountryReceived(ctx context.Context, countryCode string) ([]ESCVoteAverage, error)
	// ESCCountryGiven is the mirror of ESCCountryReceived: per country the
	// given one voted for, its average points there, best average first.
	ESCCountryGiven(ctx context.Context, countryCode string) ([]ESCVoteAverage, error)
	// ESCWinnerCountries returns every country that ever won the contest
	// with its number of wins, most wins first (the code breaks ties).
	// Shared first places all count: the four 1969 winners each have one.
	ESCWinnerCountries(ctx context.Context) ([]ESCWinner, error)
	// ESCVoterFavourites returns, per country that ever received a vote, the
	// average points of the votes cast for it across the whole history
	// (finals and semi-finals together), best average first. Unfiltered: the
	// dashboard applies its own minimum-vote threshold.
	ESCVoterFavourites(ctx context.Context) ([]ESCVoteAverage, error)
	// ESCJuryFavourites is the jury half of ESCVoterFavourites: per country
	// that ever received a published jury score, the average of those jury
	// points, best average first. Rows without a jury split (NULL, mostly
	// pre-2016 editions) do not count as jury votes, so the ranking covers
	// fewer editions. Unfiltered, thresholded by the dashboard.
	ESCJuryFavourites(ctx context.Context) ([]ESCVoteAverage, error)
	// ListESCEntriesWithoutYouTube returns every entry whose youtube_url is
	// missing (NULL, empty or blank), newest edition first: the admin panel's
	// to-do list of links the dataset never carried. Only the identity and
	// naming fields are filled in (year, country code and names, performer,
	// song); the result fields keep their zero values.
	ListESCEntriesWithoutYouTube(ctx context.Context) ([]ESCEntry, error)
	// UpdateESCEntry rewrites one entry's performer, song and youtube_url, and
	// recomputes its search keys from the new names. The entry is identified by
	// its natural key (year, country_code plus the performer and song it has
	// now), because that key is what an edit may change. ErrNotFound when no
	// entry matches, ErrESCDuplicate when the new values collide with another
	// entry's identity key. An empty YouTubeURL clears the link (stored NULL).
	UpdateESCEntry(ctx context.Context, upd ESCEntryUpdate) (ESCEntry, error)
}

// ESCWinner is one row of the all-time win table of the ESC dashboard.
type ESCWinner struct {
	CountryCode string
	Wins        int
}

// ESCCountryVote is one country's vote for another country in one round.
// TelePoints/JuryPoints are -1 when the dataset does not publish that half of
// the vote for the round (the pie only offers the group when the round has
// published values; -1 keeps the struct comparable and lets the handler emit
// JSON null).
type ESCCountryVote struct {
	Round      string // esc_votes.round: 'final', 'semi-final', 'semi-final-1', 'semi-final-2'
	FromCode   string
	FromNamePl string
	Points     int
	TelePoints int // -1 = not published for that round
	JuryPoints int // -1 = not published for that round
}

// ESCCountryAverage is one country's final-points average over a window of
// editions.
type ESCCountryAverage struct {
	CountryCode string
	AvgPoints   int
	Finals      int
}

// ESCVoteAverage is one country's average points towards (or from) another
// country over the whole history, all rounds together. The dashboard's two
// favourites rankings reuse it for the total vote and for the jury half (where
// AvgPoints averages jury_points and VoteCount counts the rows that published
// one).
type ESCVoteAverage struct {
	CountryCode string  // the other country of the pair
	AvgPoints   float64 // mean of total_points over VoteCount votes
	VoteCount   int
}
