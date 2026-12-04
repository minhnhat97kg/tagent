package sidebar

// paneIndexOf is the cursor index of paneID among selectable rows.
func paneIndexOf(rows []Row, paneID string) (int, bool) {
	i := 0
	for _, r := range rows {
		if !isSelectablePaneRow(r) {
			continue
		}
		if r.PaneID == paneID {
			return i, true
		}
		i++
	}
	return 0, false
}

// ─── Cursor ─────────────────────────────────────────────────────────────────
//
// The cursor is an INDEX in the list of pane rows (headers excluded), like
// the reference implementation (state/global.rs `selected_pane_row`), but
// applyRows re-resolves it by pane id on every rebuild: a pane added,
// removed or regrouped above it no longer moves the highlight to another
// pane (the reference only clamps `>= len`).

// isSelectablePaneRow reports whether row r is an actual pane row that the
// cursor can select — headers, subagent branches (IsSubagentChild), and the
// "what it's doing" line (IsInfoChild) are all excluded, for the same reason
// and in the same place, so the three kinds of "not a pane" row never drift
// out of sync across the three functions below.
func isSelectablePaneRow(r Row) bool {
	return !r.IsHeader && !r.IsSubagentChild && !r.IsInfoChild && !r.IsRepoAgent
}

// paneRowCount counts the selectable pane rows — this is the "length" the
// cursor moves/clamps against, corresponding to `pane_row_targets` in the
// reference implementation.
func paneRowCount(rows []Row) int {
	n := 0
	for _, r := range rows {
		if isSelectablePaneRow(r) {
			n++
		}
	}
	return n
}

// paneRowAt returns the FULL Row of the `cursor`-th pane row (counting skips
// headers and subagent branches). ok = false when cursor is out of range or
// the list is empty.
func paneRowAt(rows []Row, cursor int) (Row, bool) {
	i := 0
	for _, r := range rows {
		if !isSelectablePaneRow(r) {
			continue
		}
		if i == cursor {
			return r, true
		}
		i++
	}
	return Row{}, false
}

// paneIDAt returns the pane id of the `cursor`-th pane row — see paneRowAt.
func paneIDAt(rows []Row, cursor int) (string, bool) {
	row, ok := paneRowAt(rows, cursor)
	return row.PaneID, ok
}

// rowIndexOfCursor returns the INDEX WITHIN rows (headers included) of the
// `cursor`-th pane row — this is the "line" that scroll.go needs to keep the
// cursor within the viewport. ok = false when no pane row matches (empty
// list or cursor out of range); in that case there's nothing to scroll to.
func rowIndexOfCursor(rows []Row, cursor int) (int, bool) {
	i := 0
	for idx, r := range rows {
		if !isSelectablePaneRow(r) {
			continue
		}
		if i == cursor {
			return idx, true
		}
		i++
	}
	return 0, false
}

// clampCursor clamps the cursor into a valid range after the list changes.
// Like the reference implementation's `rebuild_row_targets`: it ONLY pulls
// back to `count-1` when the cursor has gone past the end of the list; an
// empty list leaves the old value unchanged (nothing to clamp into, and the
// old value is still useful if the list grows back). There's an added
// lower-bound clamp (`cursor < 0`) that the reference implementation doesn't
// need because Rust's `usize` can't go negative — Go uses int, so it's
// clamped here just to be safe.
func clampCursor(cursor, count int) int {
	if count == 0 {
		return cursor
	}
	if cursor < 0 {
		return 0
	}
	if cursor >= count {
		return count - 1
	}
	return cursor
}

// moveCursor adds delta to cursor, clamping at the edges — no wraparound.
// Returns the new cursor and whether it actually moved (like the reference
// implementation's `move_pane_selection`: false when the list is empty or
// already at the edge, never snapping the cursor back to 0).
func moveCursor(cursor, delta, count int) (int, bool) {
	if count == 0 {
		return cursor, false
	}
	next := cursor + delta
	if next < 0 || next >= count {
		return cursor, false
	}
	return next, true
}
