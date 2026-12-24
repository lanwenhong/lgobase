package orm

import (
	"fmt"
	"strings"
	"time"

	"github.com/lanwenhong/lgobase/orm/internal/identifier"
)

const maxMonthlyShardRange = 1200

// MonthlyShardTable returns a safely validated table name with a UTC YYYYMM
// suffix. Qualified bases keep their schema/database components, for example
// app.orders becomes app.orders_202601.
func MonthlyShardTable(base string, at time.Time) (string, error) {
	if err := identifier.Validate(base, false); err != nil {
		return "", err
	}
	utc := at.UTC()
	if utc.Year() < 1 || utc.Year() > 9999 {
		return "", fmt.Errorf("%w: shard year %d", ErrInvalidValues, utc.Year())
	}
	parts := strings.Split(base, ".")
	last := len(parts) - 1
	parts[last] = fmt.Sprintf("%s_%04d%02d", parts[last], utc.Year(), int(utc.Month()))
	name := strings.Join(parts, ".")
	if err := identifier.Validate(name, false); err != nil {
		return "", err
	}
	return name, nil
}

// MonthlyShardTables returns an ordered half-open range [start, end) of
// monthly shard names. The range is bounded to prevent accidental unbounded
// table expansion from request-controlled dates.
func MonthlyShardTables(base string, start, end time.Time) ([]string, error) {
	startUTC := start.UTC()
	endUTC := end.UTC()
	startMonth := time.Date(startUTC.Year(), startUTC.Month(), 1, 0, 0, 0, 0, time.UTC)
	endMonth := time.Date(endUTC.Year(), endUTC.Month(), 1, 0, 0, 0, 0, time.UTC)
	if !endMonth.After(startMonth) {
		return nil, fmt.Errorf("%w: shard range end must be after start", ErrInvalidValues)
	}
	months := (endMonth.Year()-startMonth.Year())*12 + int(endMonth.Month()-startMonth.Month())
	if months > maxMonthlyShardRange {
		return nil, fmt.Errorf("%w: shard range exceeds %d months", ErrInvalidValues, maxMonthlyShardRange)
	}
	result := make([]string, 0, months)
	for offset := 0; offset < months; offset++ {
		at := startMonth.AddDate(0, offset, 0)
		name, err := MonthlyShardTable(base, at)
		if err != nil {
			return nil, err
		}
		result = append(result, name)
	}
	return result, nil
}

// TableForMonth creates a query targeting the validated monthly shard.
func (db *DB) TableForMonth(base string, at time.Time) (*Query, error) {
	if db == nil || db.dialect == nil {
		return nil, fmt.Errorf("%w: nil ORM database", ErrInvalidConfig)
	}
	table, err := MonthlyShardTable(base, at)
	if err != nil {
		return nil, err
	}
	return db.NewQuery().Table(table), nil
}

// TableForMonth creates a query targeting the validated monthly shard inside
// the transaction's configured dialect.
func (tx *Tx) TableForMonth(base string, at time.Time) (*Query, error) {
	if tx == nil || tx.dialect == nil {
		return nil, fmt.Errorf("%w: nil transaction", ErrInvalidConfig)
	}
	table, err := MonthlyShardTable(base, at)
	if err != nil {
		return nil, err
	}
	return tx.NewQuery().Table(table), nil
}
