package sessions

import (
	"context"
	"database/sql"
	"time"

	"github.com/lotekrelay/icebath/v2/internal/sessions"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
)

// insightWait bounds how long insights queries wait for a contending process lock.
const insightWait = time.Second

// startBound converts after to Unix seconds. Separating whole seconds from nanoseconds avoids
// int64 overflow for zero or out-of-range timestamps.
func startBound(after time.Time) float64 {
	return float64(after.Unix()) + float64(after.Nanosecond())/1e9
}

// windowed builds a WHERE predicate and argument list filtering sessions started at or after after, the bound that Insights also reads,
// optionally restricted to profile (using an alias like "s.").
func windowed(alias, profile string, after time.Time) (string, []any) {
	where, args := alias+"started_at >= ?", []any{startBound(after)}
	if profile != "" {
		where, args = where+" AND "+alias+"profile = ?", append(args, profile)
	}
	return where, args
}

// usedSQL matches the session records under alias that a usage query reads: the sessions it counts, and the uncounted records that
// spent something, like the segments that a compression closed. An empty record that spent nothing adds to no sum, and leaving it out
// keeps out of the answer a day or a model with nothing but such records.
func usedSQL(alias string) string {
	return "(" + countedSQL(alias) + " OR " + spentSQL(alias) + ")"
}

// listedCount counts the sessions among the grouped records under alias the way a listing shows them, each conversation once.
func listedCount(alias string) string {
	return "COUNT(CASE WHEN " + countedSQL(alias) + " THEN 1 END)"
}

// sessionSums starts the select list that every session-level usage query shares over the records under alias s: their tokens and
// costs. listedCount and sessionTail follow with the sessions, model calls and tool calls, in the order that sessionRow scans.
const sessionSums = `SUM(s.input_tokens), SUM(s.output_tokens), SUM(s.cache_read_tokens), SUM(s.cache_write_tokens), SUM(s.reasoning_tokens),
	COALESCE(SUM(s.estimated_cost_usd), 0), COALESCE(SUM(s.actual_cost_usd), 0), `

// sessionTail ends the select list that sessionSums starts.
const sessionTail = `, SUM(COALESCE(s.api_call_count, 0)), SUM(COALESCE(s.tool_call_count, 0))`

// sessionRow scans the columns that sessionSums, listedCount and sessionTail select into row, after the grouping keys in keys and
// before the values in more.
func sessionRow(rows interface{ Scan(...any) error }, row *sessions.UsageRow, keys []any, more ...any) error {
	var input, output, cacheRead, cacheWrite, reasoning, calls, tools sql.NullInt64
	fields := append(keys, &input, &output, &cacheRead, &cacheWrite, &reasoning, &row.Estimated, &row.Actual, &row.Sessions, &calls, &tools)
	if err := rows.Scan(append(fields, more...)...); err != nil {
		return err
	}
	row.Input, row.Output, row.CacheRead, row.CacheWrite = summed(input), summed(output), summed(cacheRead), summed(cacheWrite)
	row.Reasoning, row.Calls, row.ToolCalls = summed(reasoning), summed(calls), summed(tools)
	return nil
}

// summed converts a nullable SQL integer sum to *int64 (nil when NULL).
func summed(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.Int64
}

// averaged converts a nullable SQL float average to *float64 (nil when NULL).
func averaged(n sql.NullFloat64) *float64 {
	if !n.Valid {
		return nil
	}
	return &n.Float64
}

// usedAt converts a Unix-seconds timestamp to time.Time, returning zero for NULL or untrusted values.
func usedAt(at sql.NullFloat64) time.Time {
	if !at.Valid || !sessions.Trusted(at.Float64) {
		return time.Time{}
	}
	return fromSeconds(at.Float64)
}

// dashboard executes a read-only analytics query with retries and scans each row with scan.
func (s *store) dashboard(ctx context.Context, query string, args []any,
	scan func(rows *sql.Rows, row *sessions.UsageRow) error) ([]sessions.UsageRow, error) {
	var out []sessions.UsageRow
	err := s.readRetrying(ctx, func(db *sql.DB) error {
		out = nil
		rows, err := db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var row sessions.UsageRow
			if err := scan(rows, &row); err != nil {
				return err
			}
			out = append(out, row)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DailyUsage aggregates session metrics by local start calendar day in ascending date order.
// Timestamps that SQLite cannot map to a calendar day group under "".
func (s *store) DailyUsage(ctx context.Context, profile string, after time.Time) ([]sessions.UsageRow, error) {
	where, args := windowed("s.", profile, after)
	return s.dashboard(ctx, `SELECT COALESCE(date(s.started_at, 'unixepoch', 'localtime'), '') AS day, `+sessionSums+listedCount("s")+sessionTail+`
		FROM sessions s WHERE `+where+` AND `+usedSQL("s")+` GROUP BY day ORDER BY day`, args, func(rows *sql.Rows, row *sessions.UsageRow) error {
		return sessionRow(rows, row, []any{&row.Day})
	})
}

// ModelUsage aggregates session metrics by model (excluding NULL models), ordered by total tokens descending.
func (s *store) ModelUsage(ctx context.Context, profile string, after time.Time) ([]sessions.UsageRow, error) {
	where, args := windowed("s.", profile, after)
	return s.dashboard(ctx, `SELECT s.model, `+sessionSums+listedCount("s")+sessionTail+`
		FROM sessions s WHERE `+where+` AND `+usedSQL("s")+` AND s.model IS NOT NULL
		GROUP BY s.model ORDER BY SUM(s.input_tokens) + SUM(s.output_tokens) DESC`, args, func(rows *sql.Rows, row *sessions.UsageRow) error {
		return sessionRow(rows, row, []any{&row.Model})
	})
}

// UsageSummary returns aggregate session metrics in a single row, optionally restricted to sessions with a non-empty model.
func (s *store) UsageSummary(ctx context.Context, profile string, after time.Time, modelRows bool) (sessions.UsageRow, error) {
	where, args := windowed("s.", profile, after)
	if modelRows {
		where += ` AND s.model IS NOT NULL AND s.model != ''`
	}
	var row sessions.UsageRow
	err := s.readRetrying(ctx, func(db *sql.DB) error {
		row = sessions.UsageRow{}
		// Aggregate without GROUP BY always produces a single row, even with zero matching sessions.
		return sessionRow(db.QueryRowContext(ctx, `SELECT `+sessionSums+listedCount("s")+sessionTail+` FROM sessions s WHERE `+where+` AND `+
			usedSQL("s"), args...), &row, nil)
	})
	if err != nil {
		return sessions.UsageRow{}, err
	}
	return row, nil
}

// SessionRoutes aggregates non-empty-model session metrics by model and billing provider (normalizing NULL to ""),
// ordered by total tokens descending. AverageTokens divides the input and output tokens on the route by the sessions it counts.
func (s *store) SessionRoutes(ctx context.Context, profile string, after time.Time) ([]sessions.UsageRow, error) {
	where, args := windowed("s.", profile, after)
	return s.dashboard(ctx, `SELECT s.model, COALESCE(s.billing_provider, ''), `+sessionSums+listedCount("s")+sessionTail+`, MAX(s.started_at),
		CAST(SUM(COALESCE(s.input_tokens, 0) + COALESCE(s.output_tokens, 0)) AS REAL) / NULLIF(`+listedCount("s")+`, 0)
		FROM sessions s WHERE `+where+` AND `+usedSQL("s")+` AND s.model IS NOT NULL AND s.model != ''
		GROUP BY s.model, COALESCE(s.billing_provider, '') ORDER BY COALESCE(SUM(s.input_tokens), 0) + COALESCE(SUM(s.output_tokens), 0) DESC`, args,
		func(rows *sql.Rows, row *sessions.UsageRow) error {
			var last, average sql.NullFloat64
			if err := sessionRow(rows, row, []any{&row.Model, &row.Provider}, &last, &average); err != nil {
				return err
			}
			row.LastUsed, row.AverageTokens = usedAt(last), averaged(average)
			return nil
		})
}

// RouteToolCalls sums tool call counts across the (model, billing_provider) groups of SessionRoutes.
func (s *store) RouteToolCalls(ctx context.Context, profile string, after time.Time) ([]sessions.UsageRow, error) {
	where, args := windowed("s.", profile, after)
	return s.dashboard(ctx, `SELECT s.model, COALESCE(s.billing_provider, ''), SUM(COALESCE(s.tool_call_count, 0))
		FROM sessions s WHERE `+where+` AND `+usedSQL("s")+` AND s.model IS NOT NULL AND s.model != ''
		GROUP BY s.model, COALESCE(s.billing_provider, '')`, args, func(rows *sql.Rows, row *sessions.UsageRow) error {
		var tools sql.NullInt64
		if err := rows.Scan(&row.Model, &row.Provider, &tools); err != nil {
			return err
		}
		row.ToolCalls = summed(tools)
		return nil
	})
}

// callSessions counts the sessions under alias s behind the grouped attribution rows under alias u, each conversation once
// (countedSQL).
func callSessions() string {
	return "COUNT(DISTINCT CASE WHEN " + countedSQL("s") + " THEN u.session_id END)"
}

// CallRoutes aggregates main-loop attribution rows (task == "", non-empty model) by model and billing provider,
// ordered by total tokens descending. AverageTokens divides total input and output tokens on the route by counted sessions.
func (s *store) CallRoutes(ctx context.Context, profile string, after time.Time) ([]sessions.UsageRow, error) {
	where, args := windowed("s.", profile, after)
	return s.dashboard(ctx, `SELECT u.model, u.billing_provider, SUM(u.input_tokens), SUM(u.output_tokens), SUM(u.cache_read_tokens),
		SUM(u.cache_write_tokens), SUM(u.reasoning_tokens), COALESCE(SUM(u.estimated_cost_usd), 0), COALESCE(SUM(u.actual_cost_usd), 0),
		`+callSessions()+`, SUM(COALESCE(u.api_call_count, 0)), MAX(u.last_seen),
		CAST(SUM(COALESCE(u.input_tokens, 0) + COALESCE(u.output_tokens, 0)) AS REAL) / NULLIF(`+callSessions()+`, 0)
		FROM session_model_usage u JOIN sessions s ON s.id = u.session_id
		WHERE `+where+` AND u.model IS NOT NULL AND u.model != '' AND u.task = ''
		GROUP BY u.model, u.billing_provider ORDER BY COALESCE(SUM(u.input_tokens), 0) + COALESCE(SUM(u.output_tokens), 0) DESC`, args,
		func(rows *sql.Rows, row *sessions.UsageRow) error {
			var input, output, cacheRead, cacheWrite, reasoning, calls sql.NullInt64
			var last, average sql.NullFloat64
			if err := rows.Scan(&row.Model, &row.Provider, &input, &output, &cacheRead, &cacheWrite, &reasoning, &row.Estimated, &row.Actual,
				&row.Sessions, &calls, &last, &average); err != nil {
				return err
			}
			row.Input, row.Output, row.CacheRead, row.CacheWrite = summed(input), summed(output), summed(cacheRead), summed(cacheWrite)
			row.Reasoning, row.Calls, row.LastUsed, row.AverageTokens = summed(reasoning), summed(calls), usedAt(last), averaged(average)
			return nil
		})
}

// TaskRoutes aggregates task attribution rows (task != "") by model, task, and billing provider,
// ordered by total tokens descending.
func (s *store) TaskRoutes(ctx context.Context, profile string, after time.Time) ([]sessions.UsageRow, error) {
	where, args := windowed("s.", profile, after)
	return s.dashboard(ctx, `SELECT u.model, u.task, u.billing_provider, SUM(u.input_tokens), SUM(u.output_tokens), SUM(u.cache_read_tokens),
		SUM(u.cache_write_tokens), SUM(u.reasoning_tokens), COALESCE(SUM(u.estimated_cost_usd), 0), COALESCE(SUM(u.actual_cost_usd), 0),
		`+callSessions()+`, SUM(COALESCE(u.api_call_count, 0)), MAX(u.last_seen)
		FROM session_model_usage u JOIN sessions s ON s.id = u.session_id
		WHERE `+where+` AND u.task != ''
		GROUP BY u.model, u.task, u.billing_provider ORDER BY SUM(u.input_tokens) + SUM(u.output_tokens) DESC`, args,
		func(rows *sql.Rows, row *sessions.UsageRow) error {
			var input, output, cacheRead, cacheWrite, reasoning, calls sql.NullInt64
			var last sql.NullFloat64
			if err := rows.Scan(&row.Model, &row.Task, &row.Provider, &input, &output, &cacheRead, &cacheWrite, &reasoning, &row.Estimated,
				&row.Actual, &row.Sessions, &calls, &last); err != nil {
				return err
			}
			row.Input, row.Output, row.CacheRead, row.CacheWrite = summed(input), summed(output), summed(cacheRead), summed(cacheWrite)
			row.Reasoning, row.Calls, row.LastUsed = summed(reasoning), summed(calls), usedAt(last)
			return nil
		})
}

// Unlisted lists the session records in profile (or in every profile when empty) started at or after since that a listing leaves out
// while their usage counts: the segments that a compression continued or a reset superseded, and empty records that spent something.
// Newest started first.
func (s *store) Unlisted(ctx context.Context, profile string, since time.Time) ([]*sessionsv1.Session, error) {
	where, args := windowed("s.", profile, since)
	var out []*sessionsv1.Session
	err := s.readRetrying(ctx, func(db *sql.DB) error {
		var err error
		out, err = listRows(ctx, db, false, `SELECT `+columns+` FROM sessions s WHERE `+where+` AND NOT `+countedSQL("s")+` AND `+spentSQL("s")+
			` ORDER BY s.started_at DESC, s.id DESC`, args...)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ToolResults counts tool result messages (including rewound, compacted, and model-only rows) by session ID and tool name.
func (s *store) ToolResults(ctx context.Context, ids []string) (map[string]map[string]int64, error) {
	var out map[string]map[string]int64
	err := s.readWaiting(ctx, insightWait, func(q querier) error {
		out = map[string]map[string]int64{}
		for _, group := range chunks(ids) {
			rows, err := q.QueryContext(ctx, `SELECT session_id, tool_name, COUNT(*) FROM messages
				WHERE session_id IN (`+marks(len(group))+`) AND role = 'tool' AND tool_name IS NOT NULL
				GROUP BY session_id, tool_name`, strings2any(group)...)
			if err != nil {
				return err
			}
			if err := resultCounts(rows, out); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// resultCounts accumulates tool result counts from rows into by and closes rows.
func resultCounts(rows *sql.Rows, by map[string]map[string]int64) error {
	defer rows.Close()
	for rows.Next() {
		var session, tool string
		var n int64
		if err := rows.Scan(&session, &tool, &n); err != nil {
			return err
		}
		if by[session] == nil {
			by[session] = map[string]int64{}
		}
		by[session][tool] += n
	}
	return rows.Err()
}

// MessageStats counts total and per-role messages across ids (including rewound, compacted, and model-only rows).
func (s *store) MessageStats(ctx context.Context, ids []string) (sessions.MessageStats, error) {
	var out sessions.MessageStats
	err := s.readWaiting(ctx, insightWait, func(q querier) error {
		out = sessions.MessageStats{}
		for _, group := range chunks(ids) {
			var total int64
			var user, assistant, tool sql.NullInt64
			if err := q.QueryRowContext(ctx, `SELECT COUNT(*), SUM(CASE WHEN role = 'user' THEN 1 ELSE 0 END),
				SUM(CASE WHEN role = 'assistant' THEN 1 ELSE 0 END), SUM(CASE WHEN role = 'tool' THEN 1 ELSE 0 END)
				FROM messages WHERE session_id IN (`+marks(len(group))+`)`, strings2any(group)...).Scan(&total, &user, &assistant, &tool); err != nil {
				return err
			}
			out.Total += total
			out.User, out.Assistant, out.Tool = added(out.User, user), added(out.Assistant, assistant), added(out.Tool, tool)
		}
		return nil
	})
	if err != nil {
		return sessions.MessageStats{}, err
	}
	return out, nil
}

// added sums a running nullable count with another nullable count, returning nil only when both are nil.
func added(so *int64, more sql.NullInt64) *int64 {
	if !more.Valid {
		return so
	}
	if so == nil {
		return summed(more)
	}
	n := *so + more.Int64
	return &n
}
