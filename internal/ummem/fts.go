package ummem

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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

// stopwords are English function words. They match most units, which makes the
// bm25 sort over the match set expensive, and they carry almost no signal.
var stopwords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an and are as at be been but by can did do does for from had has
		have how i if in into is it its just me my no not of on or our so than that the their then there
		these they this to was we were what when where which who why will with would you your`) {
		stopwords[w] = true
	}
}

// queryWords returns the words of text that can match an index, in order.
func queryWords(text string) []string {
	var out []string
	for _, w := range wordRe.FindAllString(text, -1) {
		if strings.IndexFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
			continue
		}
		out = append(out, w)
	}
	return out
}

// contentWords drops stopwords. A query made only of stopwords keeps them all,
// so it still finds something.
func contentWords(words []string) []string {
	var out []string
	for _, w := range words {
		if !stopwords[strings.ToLower(w)] {
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return words
	}
	return out
}

// ftsMatch joins words into a safe FTS5 expression. Each word is quoted, so
// punctuation and operators in user input cannot break the query.
func ftsMatch(words []string, op string) string {
	terms := make([]string, len(words))
	for i, w := range words {
		terms[i] = `"` + w + `"`
	}
	return strings.Join(terms, op)
}

// codeLikeRe matches query text that names code: quoted text, a dotted, pathy or
// scoped token, or a bracket or operator.
var codeLikeRe = regexp.MustCompile("[\"`]|[\\p{L}\\p{N}_][./\\\\:][\\p{L}\\p{N}_]|[(){}\\[\\]<>=]")

// isCodeLike reports whether the query looks like code, so the substring index
// (fts_code) should be consulted even when the word index has hits. Identifiers
// such as memGraph or fetch_user count.
func isCodeLike(text string) bool {
	if codeLikeRe.MatchString(text) {
		return true
	}
	for _, w := range wordRe.FindAllString(text, -1) {
		if splitIdent(w) != nil {
			return true
		}
	}
	return false
}

// Query selects units by text and scope. Zero values mean "no constraint".
type Query struct {
	Text      string
	ProjectID string    // "" searches every project
	Since     time.Time // keep units that end at or after Since
	Until     time.Time // keep units that start at or before Until
	Limit     int       // default 10
	// ExcludeSession drops units that cite any trace of this session ("" keeps all).
	// It is applied in the candidate query, before the top-N cut.
	ExcludeSession string

	// MinScore drops hits whose score is below this absolute value (0 disables).
	// Scores are bm25 with the sign flipped, so higher is better. Unlike
	// MinScoreRatio it does not depend on the best hit, so it can return nothing.
	MinScore float64
	// MinScoreRatio drops hits scoring below this fraction of the best hit's
	// score (0 disables). It trims the weak tail that OR-joined terms let in.
	MinScoreRatio float64
	// MaxChars caps the total length in runes of hit Text (0 disables). The
	// best hit is always returned. Within the budget, turn hits are preferred
	// over window hits; then the rest fill any remaining room. A hit that would
	// exceed the budget is skipped, so shorter hits after it can still fit.
	// Output stays in rank order.
	MaxChars int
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

// Search runs lexical retrieval over the word index and, when the query looks
// like code or the word index is thin, the substring index. It keeps the best
// rank per unit and walks units best-first. Project and time filters are
// applied inside the candidate query, so they narrow the top-N cut instead of
// trimming it afterwards.
//
// Query terms are the non-stopword words of Query.Text (all words if none are
// left). Retrieval is OR over those terms, ranked by bm25.
//
// Dedupe rule: a unit is kept only if none of its traces already appears in a
// kept hit. Each trace is therefore reported at most once. Consequence: a
// lower-ranked unit that overlaps a kept hit is dropped even if it also cites
// a trace not yet reported. This is deliberate for v1 (each trace once, no
// partial units); a narrower rule would need to trim unit text.
func (s *Store) Search(ctx context.Context, q Query) ([]Hit, error) {
	words := queryWords(q.Text)
	if len(words) == 0 {
		return nil, nil
	}
	limit := q.Limit
	if limit <= 0 {
		limit = 10
	}
	terms := contentWords(words)
	match := ftsMatch(terms, " OR ")
	b := timeBounds{since: nanosOrZero(q.Since), until: nanosOrZero(q.Until), project: q.ProjectID, exclude: q.ExcludeSession}
	best := map[int64]float64{} // unit id -> bm25 rank (lower is better)
	// AND over the terms is cheap: it intersects posting lists. The OR pass,
	// which scores every unit that has any term, is skipped when AND alone
	// fills the candidate cut.
	wide := true
	if len(terms) > 1 {
		n, err := s.rank(ctx, best, "fts_text", ftsMatch(terms, " AND "), b)
		if err != nil {
			return nil, err
		}
		wide = n < candidatesPerIndex
	}
	if wide {
		if _, err := s.rank(ctx, best, "fts_text", match, b); err != nil {
			return nil, err
		}
	}
	// The trigram index is slow for ordinary words and mostly repeats the word
	// index, so it runs for code-like queries or when the word index is thin.
	if isCodeLike(q.Text) || len(best) < limit {
		if _, err := s.rank(ctx, best, "fts_code", match, b); err != nil {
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

	// Live candidates in rank order, with the score filters applied.
	var cands []Hit
	var top float64 // score of the first live candidate
	for _, id := range ids {
		score := -best[id]
		if q.MinScore > 0 && score < q.MinScore {
			break // ids are best-first, so every later candidate is weaker
		}
		if len(cands) > 0 && q.MinScoreRatio > 0 && score < q.MinScoreRatio*top {
			break
		}
		hit, ok, err := s.loadHit(ctx, id)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if len(cands) == 0 {
			top = score
		}
		hit.Score = score
		cands = append(cands, hit)
	}
	return selectHits(cands, limit, q.MaxChars), nil
}

// selectHits applies dedupe and the size budget to candidates given in rank
// order, and returns the kept hits in rank order. With maxChars 0 it keeps the
// first limit hits that do not repeat a trace. Otherwise the best candidate is
// kept whatever its size, then turn hits fill the budget, then the other kinds.
func selectHits(cands []Hit, limit, maxChars int) []Hit {
	picked := make([]bool, len(cands))
	seen := map[int64]bool{}
	used := 0 // runes of hit text kept so far
	n := 0    // hits kept so far
	free := func(h Hit) bool {
		for _, tid := range h.TraceIDs {
			if seen[tid] {
				return false
			}
		}
		return true
	}
	take := func(i int) {
		picked[i] = true
		n++
		used += utf8.RuneCountInString(cands[i].Text)
		for _, tid := range cands[i].TraceIDs {
			seen[tid] = true
		}
	}
	if maxChars <= 0 {
		for i := range cands {
			if n == limit {
				break
			}
			if free(cands[i]) {
				take(i)
			}
		}
	} else if len(cands) > 0 {
		take(0)
		for _, pass := range []func(Hit) bool{
			func(h Hit) bool { return h.Kind == "turn" },
			func(Hit) bool { return true },
		} {
			for i := 1; i < len(cands) && n < limit; i++ {
				if picked[i] || !pass(cands[i]) || !free(cands[i]) {
					continue
				}
				if used+utf8.RuneCountInString(cands[i].Text) > maxChars {
					continue
				}
				take(i)
			}
		}
	}
	var hits []Hit
	for i := range cands {
		if picked[i] {
			hits = append(hits, cands[i])
		}
	}
	return hits
}

// rank records in best the lowest (best) bm25 rank of each unit that matches
// match in table tbl, within the scope and time bounds. It returns how many
// candidate rows the index gave back.
func (s *Store) rank(ctx context.Context, best map[int64]float64, tbl, match string, b timeBounds) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+tbl+`.rowid, `+tbl+`.rank FROM `+tbl+`
		JOIN context_units u ON u.id = `+tbl+`.rowid
		WHERE `+tbl+` MATCH ?
		  AND (? = '' OR u.project_id = ?)
		  AND (? = 0 OR u.t_end >= ?)
		  AND (? = 0 OR u.t_start <= ?)
		  AND (? = '' OR NOT EXISTS (SELECT 1 FROM context_unit_traces ct
		       JOIN traces t ON t.id = ct.trace_id
		       WHERE ct.unit_id = u.id AND t.session_id = ?))
		ORDER BY `+tbl+`.rank LIMIT ?`,
		match, b.project, b.project, b.since, b.since, b.until, b.until, b.exclude, b.exclude, candidatesPerIndex)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var id int64
		var rank float64
		if err := rows.Scan(&id, &rank); err != nil {
			return n, err
		}
		n++
		if old, ok := best[id]; !ok || rank < old {
			best[id] = rank
		}
	}
	return n, rows.Err()
}

// timeBounds are Query's filters in SQL form; zero means unconstrained.
type timeBounds struct {
	project      string
	since, until int64
	exclude      string // session whose units are dropped
}

func nanosOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

// loadHit returns the unit with its live traces, if it cites no tombstoned
// trace. A window's text is assembled from its traces, since windows store none.
// Scope and time filters were already applied to the candidate query.
func (s *Store) loadHit(ctx context.Context, id int64) (Hit, bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id, u.kind, u.project_id, u.text,
		ct.trace_id, t.text, t.tombstoned_at IS NOT NULL
		FROM context_units u
		JOIN context_unit_traces ct ON ct.unit_id = u.id
		JOIN traces t ON t.id = ct.trace_id
		WHERE u.id = ? ORDER BY ct.ord`, id)
	if err != nil {
		return Hit{}, false, err
	}
	defer rows.Close()
	var h Hit
	var stored string
	var texts []string
	for rows.Next() {
		var tid int64
		var text string
		var tombstoned bool
		if err := rows.Scan(&h.UnitID, &h.Kind, &h.ProjectID, &stored, &tid, &text, &tombstoned); err != nil {
			return Hit{}, false, err
		}
		if tombstoned {
			return Hit{}, false, nil
		}
		h.TraceIDs = append(h.TraceIDs, tid)
		texts = append(texts, text)
	}
	if err := rows.Err(); err != nil || len(h.TraceIDs) == 0 {
		return Hit{}, false, err
	}
	h.Text = stored
	if h.Kind == "window" {
		h.Text = strings.Join(texts, "\n")
	}
	return h, true, nil
}
