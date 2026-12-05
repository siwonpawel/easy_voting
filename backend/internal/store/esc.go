package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	db "easy-voting/backend/internal/db"
)

// Fuzzy fallback tuning. The strict substring search runs first and the
// trigram one only when it found nothing, so these knobs can only ever add
// hits to an empty result.
const (
	// escFuzzyThreshold is the word_similarity() cutoff. One typo in a word
	// scores 0.4286 for 6 letters ("blakna" ~ "blanka") and 0.4444 for 5
	// ("alcja" ~ "alicja"), so pg_trgm's own 0.6 default, or even 0.45, would
	// miss exactly the queries this fallback exists for. 0.42 is the floor
	// that still catches both, and it stays above the point where junk starts
	// to pass: an unmatched 4-letter token matches 7 rows of the 1.7k catalog
	// here, the same as at 0.45, while 0.40 lets it through to 64. Measured
	// against the imported database; treat 0.40-0.45 as the working band.
	escFuzzyThreshold = 0.42
	// escFuzzyMinTokenLen is the shortest token worth a trigram scan: a
	// 3-character token shares too few trigrams with anything, so it matches
	// half the catalog instead of filtering it.
	escFuzzyMinTokenLen = 4
)

// ESCSearch implements ESCStore. When the strict search finds nothing and every
// token is at least escFuzzyMinTokenLen characters long, the same search runs
// again with word_similarity() so a typo still finds its entry. Keeping the
// fallback here means the wizard pickers, /api/esc/search and the browse pages
// all get it.
func (s *PostgresStore) ESCSearch(ctx context.Context, year *int, tokens []string, limit int) ([]ESCEntry, error) {
	var y *int32
	if year != nil {
		v := int32(*year)
		y = &v
	}
	// A nil token slice would reach Postgres as NULL and make unnest yield
	// no rows, so an unrestricted search asks for an empty array instead.
	if tokens == nil {
		tokens = []string{}
	}
	rows, err := s.q.SearchESCEntries(ctx, db.SearchESCEntriesParams{
		Year:   y,
		Tokens: tokens,
		Limit:  int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("search esc entries: %w", err)
	}
	if len(rows) > 0 || !escFuzzyEligible(tokens) {
		return escEntriesFromSearchRows(rows), nil
	}
	fuzzyRows, err := s.q.SearchESCEntriesFuzzy(ctx, db.SearchESCEntriesFuzzyParams{
		Year:      y,
		Tokens:    tokens,
		Threshold: escFuzzyThreshold,
		Limit:     int32(limit),
	})
	if err != nil {
		// A database without pg_trgm cannot answer the fallback, and that is
		// not a fault the caller can do anything about: the strict search
		// found nothing, which is exactly what it reports.
		if escTrigramUnavailable(err) {
			return escEntriesFromSearchRows(rows), nil
		}
		return nil, fmt.Errorf("search esc entries (fuzzy): %w", err)
	}
	entries := make([]ESCEntry, 0, len(fuzzyRows))
	for _, r := range fuzzyRows {
		// Same column set as the strict query, hence the row conversion.
		entries = append(entries, escEntryFromRow(db.SearchESCEntriesRow(r)))
	}
	return entries, nil
}

// escFuzzyEligible reports whether the trigram fallback is worth running at
// all: a year-only search has no text to fuzzy-match (and would match the whole
// catalog), and one short token makes the whole scan noise.
func escFuzzyEligible(tokens []string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, token := range tokens {
		if utf8.RuneCountInString(token) < escFuzzyMinTokenLen {
			return false
		}
	}
	return true
}

// escTrigramUnavailable reports whether the fallback failed on its own
// precondition rather than on a real fault: the pg_trgm extension or its
// word_similarity() function is missing, i.e. migration 000003 was never
// applied or the PostgreSQL install ships without contrib. 42883 =
// undefined_function, 58P01 = undefined_file (no extension control file).
func escTrigramUnavailable(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "42883" || pgErr.Code == "58P01"
}

// escEntriesFromSearchRows maps the column set shared by the strict and the
// fuzzy search query to store entries.
func escEntriesFromSearchRows(rows []db.SearchESCEntriesRow) []ESCEntry {
	entries := make([]ESCEntry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, escEntryFromRow(r))
	}
	return entries
}

// ESCContestYears implements ESCStore.
func (s *PostgresStore) ESCContestYears(ctx context.Context) ([]ESCContestYear, error) {
	rows, err := s.q.ListESCContests(ctx)
	if err != nil {
		return nil, fmt.Errorf("query esc contests: %w", err)
	}
	years := make([]ESCContestYear, 0, len(rows))
	for _, r := range rows {
		years = append(years, ESCContestYear{
			Year:        int(r.Year),
			HostCountry: derefString(r.HostCountry),
			HostCity:    derefString(r.HostCity),
			EntryCount:  int(r.EntryCount),
		})
	}
	return years, nil
}

// ESCYear implements ESCStore.
func (s *PostgresStore) ESCYear(ctx context.Context, year int) ([]ESCEntry, error) {
	rows, err := s.q.ESCYearEntries(ctx, int32(year))
	if err != nil {
		return nil, fmt.Errorf("query esc year entries: %w", err)
	}
	entries := make([]ESCEntry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, escEntryFromRow(db.SearchESCEntriesRow(r)))
	}
	return entries, nil
}

// ESCCountries implements ESCStore.
func (s *PostgresStore) ESCCountries(ctx context.Context) ([]ESCCountry, error) {
	rows, err := s.q.ListESCCountries(ctx)
	if err != nil {
		return nil, fmt.Errorf("query esc countries: %w", err)
	}
	countries := make([]ESCCountry, 0, len(rows))
	for _, r := range rows {
		countries = append(countries, ESCCountry{Code: r.Code, NameEN: r.NameEn, NamePL: r.NamePl})
	}
	return countries, nil
}

// escEntryFromRow converts the column set shared by the ESC search and
// year-entry queries into an ESCEntry. Both sqlc row types have exactly the
// same fields (running_final is selected by both for that reason, even though
// only the year page charts use it), so one mapper serves them.
func escEntryFromRow(r db.SearchESCEntriesRow) ESCEntry {
	return ESCEntry{
		Year:            int(r.Year),
		CountryCode:     r.CountryCode,
		NameEN:          r.NameEn,
		NamePL:          r.NamePl,
		Performer:       r.Performer,
		Song:            r.Song,
		PlaceContest:    derefInt(r.PlaceContest),
		PlaceFinal:      derefInt(r.PlaceFinal),
		PointsFinal:     derefInt(r.PointsFinal),
		PointsTeleFinal: derefInt(r.PointsTeleFinal),
		PointsJuryFinal: derefInt(r.PointsJuryFinal),
		SFNum:           derefInt(r.SfNum),
		PlaceSF:         derefInt(r.PlaceSf),
		PointsSF:        derefInt(r.PointsSf),
		RunningFinal:    derefInt(r.RunningFinal),
		YouTubeURL:      derefString(r.YoutubeUrl),
		HasYouTube:      r.HasYoutube,
	}
}

// derefInt maps a nullable sqlc int column to *int (nil = no value).
func derefInt(v *int32) *int {
	if v == nil {
		return nil
	}
	out := int(*v)
	return &out
}

// derefString maps a nullable sqlc text column to a plain string.
func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// ESCCountryVotes implements ESCStore. Unpublished televote/jury halves arrive
// as NULL and become -1, so the handler can emit JSON null without another
// nullable type.
func (s *PostgresStore) ESCCountryVotes(ctx context.Context, year int, countryCode string) ([]ESCCountryVote, error) {
	rows, err := s.q.ESCCountryYearVotes(ctx, db.ESCCountryYearVotesParams{
		Year:      int32(year),
		ToCountry: countryCode,
	})
	if err != nil {
		return nil, fmt.Errorf("query esc country votes: %w", err)
	}
	votes := make([]ESCCountryVote, 0, len(rows))
	for _, r := range rows {
		votes = append(votes, ESCCountryVote{
			Round:      r.Round,
			FromCode:   r.FromCountry,
			FromNamePl: r.FromNamePl,
			Points:     int(r.TotalPoints),
			TelePoints: intOrMinusOne(r.TelePoints),
			JuryPoints: intOrMinusOne(r.JuryPoints),
		})
	}
	return votes, nil
}

// intOrMinusOne maps a nullable int column to -1 ("not published").
func intOrMinusOne(v *int32) int {
	if v == nil {
		return -1
	}
	return int(*v)
}

// ESCCountryAverages implements ESCStore.
func (s *PostgresStore) ESCCountryAverages(ctx context.Context, year, window int) ([]ESCCountryAverage, error) {
	rows, err := s.q.ESCCountryRecentAverages(ctx, db.ESCCountryRecentAveragesParams{
		ViewYear: int32(year),
		Window:   int32(window),
	})
	if err != nil {
		return nil, fmt.Errorf("query esc country averages: %w", err)
	}
	avgs := make([]ESCCountryAverage, 0, len(rows))
	for _, r := range rows {
		avgs = append(avgs, ESCCountryAverage{
			CountryCode: r.CountryCode,
			AvgPoints:   int(r.AvgPoints),
			Finals:      int(r.FinalsCount),
		})
	}
	return avgs, nil
}

// ESCCountryEntries implements ESCStore.
func (s *PostgresStore) ESCCountryEntries(ctx context.Context, countryCode string) ([]ESCEntry, error) {
	rows, err := s.q.ESCCountryEntries(ctx, countryCode)
	if err != nil {
		return nil, fmt.Errorf("query esc country entries: %w", err)
	}
	entries := make([]ESCEntry, 0, len(rows))
	for _, r := range rows {
		// Same column set as the search/year queries, hence the row conversion.
		entries = append(entries, escEntryFromRow(db.SearchESCEntriesRow(r)))
	}
	return entries, nil
}

// ESCCountryReceived implements ESCStore.
func (s *PostgresStore) ESCCountryReceived(ctx context.Context, countryCode string) ([]ESCVoteAverage, error) {
	rows, err := s.q.ESCCountryReceivedAverages(ctx, countryCode)
	if err != nil {
		return nil, fmt.Errorf("query esc country received averages: %w", err)
	}
	avgs := make([]ESCVoteAverage, 0, len(rows))
	for _, r := range rows {
		avgs = append(avgs, ESCVoteAverage{
			CountryCode: r.FromCountry,
			AvgPoints:   r.AvgPoints,
			VoteCount:   int(r.VoteCount),
		})
	}
	return avgs, nil
}

// ESCCountryGiven implements ESCStore.
func (s *PostgresStore) ESCCountryGiven(ctx context.Context, countryCode string) ([]ESCVoteAverage, error) {
	rows, err := s.q.ESCCountryGivenAverages(ctx, countryCode)
	if err != nil {
		return nil, fmt.Errorf("query esc country given averages: %w", err)
	}
	avgs := make([]ESCVoteAverage, 0, len(rows))
	for _, r := range rows {
		avgs = append(avgs, ESCVoteAverage{
			CountryCode: r.ToCountry,
			AvgPoints:   r.AvgPoints,
			VoteCount:   int(r.VoteCount),
		})
	}
	return avgs, nil
}

// ESCWinnerCountries implements ESCStore.
func (s *PostgresStore) ESCWinnerCountries(ctx context.Context) ([]ESCWinner, error) {
	rows, err := s.q.ESCWinnerCountries(ctx)
	if err != nil {
		return nil, fmt.Errorf("query esc winner countries: %w", err)
	}
	winners := make([]ESCWinner, 0, len(rows))
	for _, r := range rows {
		winners = append(winners, ESCWinner{CountryCode: r.CountryCode, Wins: int(r.Wins)})
	}
	return winners, nil
}

// ESCVoterFavourites implements ESCStore.
func (s *PostgresStore) ESCVoterFavourites(ctx context.Context) ([]ESCVoteAverage, error) {
	rows, err := s.q.ESCVoterFavourites(ctx)
	if err != nil {
		return nil, fmt.Errorf("query esc voter favourites: %w", err)
	}
	avgs := make([]ESCVoteAverage, 0, len(rows))
	for _, r := range rows {
		avgs = append(avgs, ESCVoteAverage{
			CountryCode: r.ToCountry,
			AvgPoints:   r.AvgPoints,
			VoteCount:   int(r.VoteCount),
		})
	}
	return avgs, nil
}

// ESCJuryFavourites implements ESCStore.
func (s *PostgresStore) ESCJuryFavourites(ctx context.Context) ([]ESCVoteAverage, error) {
	rows, err := s.q.ESCJuryFavourites(ctx)
	if err != nil {
		return nil, fmt.Errorf("query esc jury favourites: %w", err)
	}
	avgs := make([]ESCVoteAverage, 0, len(rows))
	for _, r := range rows {
		avgs = append(avgs, ESCVoteAverage{
			CountryCode: r.ToCountry,
			AvgPoints:   r.AvgPoints,
			VoteCount:   int(r.VoteCount),
		})
	}
	return avgs, nil
}

// ListESCEntriesWithoutYouTube implements ESCStore.
func (s *PostgresStore) ListESCEntriesWithoutYouTube(ctx context.Context) ([]ESCEntry, error) {
	rows, err := s.q.ListESCEntriesWithoutYouTube(ctx)
	if err != nil {
		return nil, fmt.Errorf("query esc entries without youtube: %w", err)
	}
	entries := make([]ESCEntry, 0, len(rows))
	for _, r := range rows {
		// Same column set as the search query, hence the row conversion.
		entry := escEntryFromRow(db.SearchESCEntriesRow(r))
		// Every row of this query lacks a link by definition, and a column
		// holding nothing but spaces must not reach the page as a value.
		entry.YouTubeURL, entry.HasYouTube = "", false
		entries = append(entries, entry)
	}
	return entries, nil
}

// UpdateESCEntry implements ESCStore. An empty YouTubeURL clears the link
// (NULL, which is what an entry without one looks like in the dataset), and
// the two *_norm search columns follow the new names so a renamed entry stays
// findable through /api/esc/search.
func (s *PostgresStore) UpdateESCEntry(ctx context.Context, upd ESCEntryUpdate) (ESCEntry, error) {
	var youtube *string
	if url := strings.TrimSpace(upd.YouTubeURL); url != "" {
		youtube = &url
	}
	row, err := s.q.UpdateESCEntry(ctx, db.UpdateESCEntryParams{
		Performer:     upd.Performer,
		Song:          upd.Song,
		YoutubeUrl:    youtube,
		PerformerNorm: FoldSearchToken(upd.Performer),
		SongNorm:      FoldSearchToken(upd.Song),
		Year:          int32(upd.Year),
		CountryCode:   upd.CountryCode,
		OldPerformer:  upd.OldPerformer,
		OldSong:       upd.OldSong,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ESCEntry{}, fmt.Errorf("esc entry %d/%s: %w", upd.Year, upd.CountryCode, ErrNotFound)
	}
	if err != nil {
		if escDuplicateKey(err) {
			return ESCEntry{}, fmt.Errorf("esc entry %q/%q: %w", upd.Performer, upd.Song, ErrESCDuplicate)
		}
		return ESCEntry{}, fmt.Errorf("update esc entry: %w", err)
	}
	return ESCEntry{
		Year:        int(row.Year),
		CountryCode: row.CountryCode,
		Performer:   row.Performer,
		Song:        row.Song,
		YouTubeURL:  derefString(row.YoutubeUrl),
		HasYouTube:  row.HasYoutube,
	}, nil
}

// escDuplicateKey reports whether an update failed on the catalog's unique
// identity key, i.e. the renamed entry would be a second copy of an entry that
// already exists (23505 = unique_violation).
func escDuplicateKey(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "23505"
}
