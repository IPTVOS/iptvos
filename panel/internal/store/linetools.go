package store

import (
	"context"
	"errors"
	"time"
)

// The tools that delete lines by themselves (Maintenance › Tools). A deleted
// customer line is the worst mistake they can make, so each takes only a
// line that is certainly what its name says: in doubt a line stays. What
// decides is written here once, and both the list a tool shows and the
// DELETE itself use it, so a line that changed in between stays.
//
//   - Money: a line with an order (of any state) or a movement in the credit
//     ledger stays, and so does one with a billing id (external_ref, a line
//     another system sold) or one that came with an import.
//   - A test line is one made as a trial whose end was never moved beyond
//     the trial (users.trial_until, set when it is made from a trial
//     package; the database clears is_trial when the end moves beyond it,
//     migration 0315). One made without a trial package has no such mark.
//     An expired test line may have cost credits when it was made (a test
//     package with a price): "Delete expired test lines" takes it all the
//     same, its end being where the trial put it; an order keeps it.
//   - Never used: the panel has noted the line's use since it was made
//     (users.use_tracked: lines from before migration 0315 and imported
//     lines are never taken, however long the history of addresses is kept),
//     and it has no first use, no address, nothing watched, no box or app
//     that was seen. Of a reseller's lines only untouched test lines: a
//     reseller on a plan pays nothing per line, so his lines leave no trace
//     of a sale.
//
// $1 is the time the list was made (nothing that became a target later is
// taken by a run that follows a preview), $2 the days of the tool.

// LineTool is a tool that deletes lines.
type LineTool string

const (
	ToolExpiredLines  LineTool = "delete_expired_lines"
	ToolExpiredTrials LineTool = "delete_expired_trials"
	ToolTestLines     LineTool = "delete_test_lines"
	ToolUnusedLines   LineTool = "delete_unused_lines"
)

const (
	// two questions, each answered from its own index: one OR over both columns reads every order per line
	lineNoOrder = `(NOT EXISTS (SELECT 1 FROM orders o WHERE o.user_id = users.id)
		AND NOT EXISTS (SELECT 1 FROM orders o WHERE o.addon_user_id = users.id))`
	lineNoMoney          = `(NOT EXISTS (SELECT 1 FROM credit_log l WHERE l.line_id = users.id) AND ` + lineNoOrder + `)`
	lineNotSoldElsewhere = `(external_ref = '' AND NOT EXISTS (SELECT 1 FROM xui_import_map m WHERE m.kind = 'line' AND m.local_id = users.id))`
	// the end is where the trial put it (or earlier)
	lineTrialUntouched = `(is_trial AND trial_until IS NOT NULL AND exp_date IS NOT NULL AND exp_date <= trial_until)`
	// an older test line has no mark: only a short one, as long as tests are
	lineTrialShort = `(is_trial AND exp_date IS NOT NULL AND (CASE WHEN trial_until IS NOT NULL THEN exp_date <= trial_until
		ELSE exp_date <= created_at + interval '7 days' END))`
)

var lineToolCond = map[LineTool]string{
	ToolExpiredLines: lineEnded + ` AND exp_date < $1::timestamptz - make_interval(days => $2::int)`,
	ToolExpiredTrials: lineEnded + ` AND exp_date < $1::timestamptz AND $2::int >= 0 AND ` + lineTrialShort + `
		AND external_ref = '' AND ` + lineNoOrder,
	ToolTestLines: lineTrialUntouched + ` AND created_at <= $1::timestamptz AND $2::int >= 0 AND active_connections = 0
		AND ` + lineNotSoldElsewhere + ` AND ` + lineNoMoney,
	ToolUnusedLines: `use_tracked AND first_used_at IS NULL AND started_at IS NULL AND start_hours IS NULL
		AND created_at < $1::timestamptz - make_interval(days => $2::int) AND active_connections = 0
		AND (owner_id IS NULL OR ` + lineTrialUntouched + `)
		AND ` + lineNotSoldElsewhere + ` AND ` + lineNoMoney + `
		AND NOT EXISTS (SELECT 1 FROM line_ips i WHERE i.user_id = users.id)
		AND NOT EXISTS (SELECT 1 FROM line_history w WHERE w.user_id = users.id)
		AND NOT EXISTS (SELECT 1 FROM stb_devices d WHERE d.user_id = users.id AND d.last_seen_at IS NOT NULL)
		AND NOT EXISTS (SELECT 1 FROM app_devices a WHERE a.user_id = users.id AND a.last_seen_at IS NOT NULL)`,
}

// ErrNoLineTool: not one of the tools that delete lines.
var ErrNoLineTool = errors.New("store: no such line tool")

// ToolLines are the lines tool would delete, as of at.
func (s *Store) ToolLines(ctx context.Context, tool LineTool, at time.Time, days int) ([]int64, error) {
	cond, ok := lineToolCond[tool]
	if !ok {
		return nil, ErrNoLineTool
	}
	return s.streamIDs(ctx, `SELECT id FROM users WHERE `+cond+` ORDER BY id`, at, days)
}

// DeleteToolLine deletes line id if it is still one tool takes, as of at;
// ErrNotFound: it is not (used, paid, extended or gone meanwhile), and stays.
func (s *Store) DeleteToolLine(ctx context.Context, tool LineTool, at time.Time, days int, id int64) (*User, error) {
	cond, ok := lineToolCond[tool]
	if !ok {
		return nil, ErrNoLineTool
	}
	var u *User
	err := retryDeadlock(func() (err error) {
		u, err = scanUser(s.pool.QueryRow(ctx, `DELETE FROM users WHERE id = $3 AND `+cond+` RETURNING `+userCols, at, days, id))
		return err
	})
	if err == nil {
		s.lists.invalidate()
	}
	return u, err
}

// MarkLinesUsed notes the first use of those of the lines that have none
// yet (users.first_used_at): "Delete lines never used" never takes them.
func (s *Store) MarkLinesUsed(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE users SET first_used_at = now() WHERE id = ANY($1) AND first_used_at IS NULL`, ids)
	return mapErr(err)
}
