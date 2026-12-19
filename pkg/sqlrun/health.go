package sqlrun

import (
	"context"
	"database/sql"
	"fmt"
)

// Check connects, runs SELECT 1 and returns the server version (SQL-FR-07).
// Both statements run in a read-only transaction, like every query.
func (d *DB) Check(ctx context.Context) (string, error) {
	ctx, cancel := d.withTimeout(ctx)
	defer cancel()
	if err := d.db.PingContext(ctx); err != nil {
		return "", d.describe(ctx, fmt.Errorf("could not connect: %w", err))
	}
	var version string
	err := d.readOnly(ctx, func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
			return fmt.Errorf("SELECT 1 failed: %w", err)
		}
		if one != 1 {
			return fmt.Errorf("SELECT 1 returned %d", one)
		}
		if err := tx.QueryRowContext(ctx, d.driver.versionQuery).Scan(&version); err != nil {
			return fmt.Errorf("could not read the server version: %w", err)
		}
		return nil
	})
	if err != nil {
		return "", d.describe(ctx, err)
	}
	return version, nil
}
