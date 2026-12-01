package store

import (
	"context"
	"fmt"

	db "easy-voting/backend/internal/db"
)

// ESCSearch implements ESCStore.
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
	entries := make([]ESCEntry, 0, len(rows))
	for _, r := range rows {
		entries = append(entries, escEntryFromRow(db.SearchESCEntriesRow(r)))
	}
	return entries, nil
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
