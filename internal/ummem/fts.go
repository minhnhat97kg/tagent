package ummem

import (
	"context"
	"database/sql"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

var wordRe = regexp.MustCompile(`[\p{L}\p{N}_]+`)

// splitForSearch appends identifier parts (snake_case, camelCase, acronyms) to
// text so "mem graph" finds "memGraph" in the word index. The original text is kept.
func splitForSearch(text string) string {
	var extra []string
	for _, w := range wordRe.FindAllString(text, -1) {
		extra = append(extra, splitIdent(w)...)
	}
	if len(extra) == 0 {
		return text
	}
	return text + "\n" + strings.Join(extra, " ")
}

// splitIdent returns the parts of an identifier, or nil if it has only one.
func splitIdent(w string) []string {
	var parts []string
	for _, seg := range strings.Split(w, "_") {
		rs := []rune(seg)
		start := 0
		for i := 1; i < len(rs); i++ {
			prev, cur := rs[i-1], rs[i]
			var next rune
			if i+1 < len(rs) {
				next = rs[i+1]
			}
			lowerToUpper := unicode.IsLower(prev) && unicode.IsUpper(cur)
			acronymEnd := unicode.IsUpper(prev) && unicode.IsUpper(cur) && unicode.IsLower(next)
			if lowerToUpper || acronymEnd {
				parts = append(parts, string(rs[start:i]))
				start = i
			}
		}
		if start < len(rs) {
			parts = append(parts, string(rs[start:]))
		}
	}
	if len(parts) < 2 {
		return nil
	}
	return parts
}

// ftsQuery turns free text into a safe FTS5 expression: each word is quoted,
// so punctuation and operators in user input cannot break the query.
func ftsQuery(text string) string {
	var terms []string
	for _, w := range wordRe.FindAllString(text, -1) {
		if strings.IndexFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
			continue
		}
		terms = append(terms, `"`+w+`"`)
	}
	return strings.Join(terms, " OR ")
}

// Query selects units by text and scope. Zero values mean "no constraint".
type Query struct {
	Text      string
	ProjectID string    // "" searches every project
	Since     time.Time // keep units that end at or after Since
	Until     time.Time // keep units that start at or before Until
	Limit     int       // default 10
}

// Hit is one search result. Each trace appears in at most one hit.
type Hit struct {
	UnitID    int64
	Kind      string
	ProjectID string
	Text      string
	TraceIDs  []int64
	Score     float64 // higher is better
}

const candidatesPerIndex = 50

// Search runs lexical retrieval over the word index and the substring index,
// keeps the best rank per unit, and walks units best-first.
//
// Dedupe rule: a unit is kept only if none of its traces already appears in a
// kept hit. Each trace is therefore reported at most once. Consequence: a
// lower-ranked unit that overlaps a kept hit is dropped even if it also cites
// a trace not yet reported. This is deliberate for v1 (each trace once, no
// partial units); a narrower rule would need to trim unit text.
func (s *Store) Search(ctx context.Context, q Query) ([]Hit, error) {
	match := ftsQuery(q.Text)
	if match == "" {
		return nil, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	best := map[int64]float64{} // unit id -> bm25 rank (lower is better)
	for _, tbl := range []string{"fts_text", "fts_code"} {
		rows, err := s.db.QueryContext(ctx, `SELECT rowid, rank FROM `+tbl+
			` WHERE `+tbl+` MATCH ? ORDER BY rank LIMIT ?`, match, candidatesPerIndex)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var rank float64
			if err := rows.Scan(&id, &rank); err != nil {
				rows.Close()
				return nil, err
			}
			if old, ok := best[id]; !ok || rank < old {
				best[id] = rank
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	ids := make([]int64, 0, len(best))
	for id := range best {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		if best[ids[i]] != best[ids[j]] {
			return best[ids[i]] < best[ids[j]]
		}
		return ids[i] < ids[j]
	})

	seen := map[int64]bool{}
	var hits []Hit
	bounds := timeBounds{since: nanosOrZero(q.Since), until: nanosOrZero(q.Until), project: q.ProjectID}
	for _, id := range ids {
		if len(hits) >= limit {
			break
		}
		hit, ok, err := s.loadHit(ctx, id, bounds)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		covered := false
		for _, tid := range hit.TraceIDs {
			if seen[tid] {
				covered = true
				break
			}
		}
		if covered {
			continue
		}
		for _, tid := range hit.TraceIDs {
			seen[tid] = true
		}
		hit.Score = -best[id]
		hits = append(hits, hit)
	}
	return hits, nil
}

// timeBounds are Query's filters in SQL form; zero means unconstrained.
type timeBounds struct {
	project      string
	since, until int64
}

func nanosOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

// loadHit returns the unit if it passes the scope and time filters and cites
// no tombstoned trace.
func (s *Store) loadHit(ctx context.Context, id int64, b timeBounds) (Hit, bool, error) {
	var h Hit
	var tStart, tEnd int64
	err := s.db.QueryRowContext(ctx, `SELECT u.id, u.kind, u.project_id, u.text, u.t_start, u.t_end
		FROM context_units u
		WHERE u.id = ?
		  AND (? = '' OR u.project_id = ?)
		  AND (? = 0 OR u.t_end >= ?)
		  AND (? = 0 OR u.t_start <= ?)
		  AND NOT EXISTS (SELECT 1 FROM context_unit_traces ct JOIN traces t ON t.id = ct.trace_id
		                  WHERE ct.unit_id = u.id AND t.tombstoned_at IS NOT NULL)`,
		id, b.project, b.project,
		b.since, b.since, b.until, b.until,
	).Scan(&h.UnitID, &h.Kind, &h.ProjectID, &h.Text, &tStart, &tEnd)
	if err == sql.ErrNoRows {
		return Hit{}, false, nil
	}
	if err != nil {
		return Hit{}, false, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT trace_id FROM context_unit_traces WHERE unit_id = ? ORDER BY ord`, id)
	if err != nil {
		return Hit{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var tid int64
		if err := rows.Scan(&tid); err != nil {
			return Hit{}, false, err
		}
		h.TraceIDs = append(h.TraceIDs, tid)
	}
	return h, true, rows.Err()
}
