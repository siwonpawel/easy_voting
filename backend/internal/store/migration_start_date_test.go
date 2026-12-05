package store

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgxpool"

	dbmigrations "easy-voting/backend/db"
)

// testDSN is the scratch database the postgres-backed tests share, or "" when
// the suite runs without one (then every such test skips).
func testDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("EASY_VOTING_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("EASY_VOTING_TEST_DATABASE_URL not set: skipping the postgres-backed store test")
	}
	return dsn
}

// migrator returns a golang-migrate instance over the embedded migrations, so a
// test can stop at one version, seed rows and step forward (and back).
func migrator(t *testing.T, dsn string) *migrate.Migrate {
	t.Helper()
	src, err := dbmigrations.FS()
	if err != nil {
		t.Fatalf("open embedded migrations: %v", err)
	}
	drv, err := iofs.New(src, ".")
	if err != nil {
		t.Fatalf("init migration source: %v", err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", drv, dsn)
	if err != nil {
		t.Fatalf("init migrate: %v", err)
	}
	return m
}

// TestMigrationVotingStartDate pins migration 000006: the two new columns, the
// backfill of the rows that existed before it, the NOT NULL it enforces and the
// down migration that removes both columns again. It walks the schema itself
// (down to 5, seed, up to 6, down to 5, up to 6) so the assertions see a real
// pre-migration table.
func TestMigrationVotingStartDate(t *testing.T) {
	dsn := testDSN(t)
	ctx := context.Background()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	const (
		withDeadline    = "migstartsA"
		withoutDeadline = "migstartsB"
	)
	dropRows := func() {
		if _, err := pool.Exec(ctx, "DELETE FROM votings WHERE code = ANY($1)",
			[]string{withDeadline, withoutDeadline}); err != nil {
			t.Fatalf("cleanup votings: %v", err)
		}
	}

	m := migrator(t, dsn)
	if err := m.Migrate(5); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate to 5: %v", err)
	}
	m.Close()
	dropRows()

	// Two rows written by the older schema: one with a deadline 3 days out,
	// one without a deadline at all.
	deadline := time.Now().Add(72 * time.Hour).Truncate(time.Second)
	if _, err := pool.Exec(ctx,
		`INSERT INTO votings (code, title, video_ids, voting_key, deadline, pin_hash)
		 VALUES ($1, 'Z terminem', 'aaaaaaaaaaa', 'migstarts-key-a', $2, '')`,
		withDeadline, deadline); err != nil {
		t.Fatalf("seed voting with deadline: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO votings (code, title, video_ids, voting_key, pin_hash)
		 VALUES ($1, 'Bez terminu', 'bbbbbbbbbbb', 'migstarts-key-b', '')`,
		withoutDeadline); err != nil {
		t.Fatalf("seed voting without deadline: %v", err)
	}

	before := time.Now()
	m = migrator(t, dsn)
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up: %v", err)
	}
	if v, _, err := m.Version(); err != nil || v != 6 {
		t.Fatalf("version after up = %d (err %v), want 6", v, err)
	}
	m.Close()

	// The backfill: the deadline day before it closes, "now" without one.
	var (
		startsAt time.Time
		creator  *string
	)
	if err := pool.QueryRow(ctx,
		"SELECT starts_at, created_by FROM votings WHERE code = $1", withDeadline).
		Scan(&startsAt, &creator); err != nil {
		t.Fatalf("read backfilled row: %v", err)
	}
	want := deadline.Add(-24 * time.Hour)
	if diff := startsAt.Sub(want); diff > time.Second || diff < -time.Second {
		t.Errorf("starts_at of the voting with a deadline = %v, want %v (±1s)",
			startsAt, want)
	}
	if creator != nil {
		t.Errorf("created_by of an older voting = %q, want NULL", *creator)
	}

	if err := pool.QueryRow(ctx,
		"SELECT starts_at FROM votings WHERE code = $1", withoutDeadline).
		Scan(&startsAt); err != nil {
		t.Fatalf("read backfilled row without deadline: %v", err)
	}
	if startsAt.Before(before.Add(-time.Minute)) || startsAt.After(time.Now().Add(time.Minute)) {
		t.Errorf("starts_at of the voting without a deadline = %v, want ≈now", startsAt)
	}

	// NOT NULL: a voting cannot be written without a start date any more.
	_, err = pool.Exec(ctx,
		`INSERT INTO votings (code, title, video_ids, voting_key, pin_hash)
		 VALUES ('migstartsC', 'Bez rozpoczęcia', 'ccccccccccc', 'migstarts-key-c', '')`)
	if err == nil || !strings.Contains(err.Error(), "starts_at") {
		t.Fatalf("insert without starts_at: err = %v, want a not-null violation", err)
	}

	// created_by references users.username.
	if _, err := pool.Exec(ctx,
		`UPDATE votings SET created_by = 'migstarts-nobody' WHERE code = $1`,
		withDeadline); err == nil || !strings.Contains(err.Error(), "created_by") {
		t.Fatalf("created_by with an unknown user: err = %v, want a foreign-key violation", err)
	}

	// Down: both columns go away.
	m = migrator(t, dsn)
	if err := m.Steps(-1); err != nil {
		t.Fatalf("migrate down: %v", err)
	}
	if v, _, err := m.Version(); err != nil || v != 5 {
		t.Fatalf("version after down = %d (err %v), want 5", v, err)
	}
	m.Close()
	for _, column := range []string{"starts_at", "created_by"} {
		if _, err := pool.Exec(ctx, "SELECT "+column+" FROM votings LIMIT 1"); err == nil {
			t.Errorf("column %s still exists after the down migration", column)
		}
	}

	// Leave the schema at the latest version for the tests that share the
	// database, and remove this test's rows.
	m = migrator(t, dsn)
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up again: %v", err)
	}
	m.Close()
	dropRows()
}
