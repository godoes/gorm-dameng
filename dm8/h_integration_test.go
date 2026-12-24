package dm8

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"
)

// TestUTCTimestampDatabase verifies INSERT and both MERGE branches on an isolated table.
// DM_TEST_DSN must point to a test database; credentials are never logged.
func TestUTCTimestampDatabase(t *testing.T) {
	dsn := os.Getenv("DM_TEST_DSN")
	if dsn == "" {
		t.Skip("set DM_TEST_DSN to run the real DM UTC regression")
	}
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid DM_TEST_DSN URL")
	}
	query := parsed.Query()
	query.Del("localTimezone")
	query.Set(TimeZoneKey, "0")
	query.Set("connectTimeout", "5000")
	parsed.RawQuery = query.Encode()
	db, err := sql.Open("dm", parsed.String())
	if err != nil {
		t.Fatalf("open DM test connection: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("close DM test connection: %v", err)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		t.Fatalf("ping DM test connection: %v", err)
	}
	table := fmt.Sprintf("UTC_REG_%d", time.Now().UnixNano())
	if _, err := db.ExecContext(ctx, "CREATE TABLE "+table+" (ID INT PRIMARY KEY, TS_VALUE TIMESTAMP(6))"); err != nil {
		t.Fatalf("create isolated UTC test table: %v", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		if _, err := db.ExecContext(cleanupCtx, "DROP TABLE "+table); err != nil {
			t.Errorf("drop isolated UTC test table %s: %v", table, err)
		}
	}()
	merge := "MERGE INTO " + table + " T USING (SELECT CAST(? AS INT) ID FROM DUAL) S ON (T.ID = S.ID) " +
		"WHEN MATCHED THEN UPDATE SET T.TS_VALUE = ? " +
		"WHEN NOT MATCHED THEN INSERT (ID, TS_VALUE) VALUES (S.ID, ?)"
	location := time.FixedZone("", 480*60)
	for _, input := range []time.Time{
		time.Date(2026, 12, 1, 0, 0, 0, 123456000, location),
		time.Date(2026, 11, 1, 0, 0, 0, 123456000, location),
		time.Date(2026, 3, 1, 0, 0, 0, 123456000, location),
		time.Date(2024, 3, 1, 0, 0, 0, 123456000, location),
		time.Date(2026, 1, 1, 0, 0, 0, 123456000, location),
		time.Date(2026, 12, 31, 23, 59, 59, 123456000, time.FixedZone("", -779*60)),
	} {
		t.Run(input.Format(time.RFC3339Nano), func(t *testing.T) {
			if _, err := db.ExecContext(ctx, "DELETE FROM "+table); err != nil {
				t.Fatalf("reset isolated test rows: %v", err)
			}
			if _, err := db.ExecContext(ctx, "INSERT INTO "+table+" (ID, TS_VALUE) VALUES (?, ?)", 1, input); err != nil {
				t.Fatalf("insert UTC timestamp: %v", err)
			}
			// ID 2 exercises the insert branch first, then updates that row to a different value.
			for _, value := range []time.Time{input.Add(time.Hour), input} {
				if _, err := db.ExecContext(ctx, merge, 2, value, value); err != nil {
					t.Fatalf("merge UTC timestamp: %v", err)
				}
				var got string
				err := db.QueryRowContext(ctx, "SELECT TO_CHAR(TS_VALUE, 'YYYY-MM-DD HH24:MI:SS.FF6') FROM "+table+" WHERE ID = 2").Scan(&got)
				if err != nil {
					t.Fatalf("read merged UTC timestamp: %v", err)
				}
				if want := value.UTC().Format("2006-01-02 15:04:05.000000"); got != want {
					t.Fatalf("stored UTC timestamp: got %q, want %q", got, want)
				}
			}
			var got time.Time
			if err := db.QueryRowContext(ctx, "SELECT TS_VALUE FROM "+table+" WHERE ID = 1").Scan(&got); err != nil {
				t.Fatalf("read inserted UTC timestamp: %v", err)
			}
			if !got.Equal(input) {
				t.Fatalf("insert round trip: got %s, want instant %s", got, input)
			}
		})
	}
}
