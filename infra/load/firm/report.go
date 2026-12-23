package main

import (
	"context"
	"fmt"
	"strings"
)

// report says what took the database's time since the last make load: the
// statements, statements inside functions included, then the biggest tables.
func report(ctx context.Context) error {
	db, err := loadDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	for _, by := range []struct{ title, order string }{
		{"Most time in all", "total_exec_time"},
		{"Slowest each time (called 20 times or more)", "mean_exec_time"},
	} {
		fmt.Printf("\n%s\n%10s %10s %10s %10s  %s\n", by.title, "calls", "total ms", "mean ms", "rows each", "statement")
		rows, err := db.Query(ctx, `
			SELECT s.calls, s.total_exec_time, s.mean_exec_time, s.rows::float8 / greatest(s.calls, 1), s.query
			FROM pg_stat_statements s JOIN pg_database d ON d.oid = s.dbid
			WHERE d.datname = $1 AND s.calls >= 20 AND s.query !~* 'pg_stat|pg_database|pg_stat_activity'
			ORDER BY `+by.order+` DESC LIMIT 20`, Name)
		if err != nil {
			return err
		}
		for rows.Next() {
			var calls int64
			var total, mean, each float64
			var query string
			if err := rows.Scan(&calls, &total, &mean, &each, &query); err != nil {
				return err
			}
			fmt.Printf("%10d %10.0f %10.2f %10.1f  %s\n", calls, total, mean, each, short(query))
		}
		rows.Close()
	}
	fmt.Printf("\nBiggest tables\n")
	rows, err := db.Query(ctx, `
		SELECT n.nspname || '.' || c.relname, pg_size_pretty(pg_total_relation_size(c.oid)), c.reltuples::bigint
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		ORDER BY pg_total_relation_size(c.oid) DESC LIMIT 10`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var name, size string
		var count int64
		if err := rows.Scan(&name, &size, &count); err != nil {
			return err
		}
		fmt.Printf("%-32s %10s %12d rows\n", name, size, count)
	}
	return rows.Err()
}

// short puts a statement on one line, cut at 160 characters.
func short(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if len(q) > 160 {
		q = q[:160] + "…"
	}
	return q
}
