// Package orchestration runs commit-based task graphs owned by one workyd.
package orchestration

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
	"github.com/sirin-interact/worky/daemon/internal/lockfile"
	"github.com/sirin-interact/worky/daemon/internal/protocol"
)

// A run is the unit of consistency. Its bounded snapshot contains the plan
// and pending work. Events, past attempts and receipts stay off that hot path.
const schema = `
CREATE TABLE meta (store_id TEXT NOT NULL);
CREATE TABLE runs (
 id TEXT PRIMARY KEY, project_id TEXT NOT NULL, seq INTEGER NOT NULL,
 released INTEGER NOT NULL, summary BLOB NOT NULL, snapshot BLOB NOT NULL
);
CREATE TABLE events (
 run_id TEXT NOT NULL, seq INTEGER NOT NULL, data BLOB NOT NULL,
 PRIMARY KEY (run_id,seq)
);
CREATE TABLE attempts (
 id TEXT PRIMARY KEY, run_id TEXT NOT NULL, task_id TEXT NOT NULL,
 tree TEXT NOT NULL, verify_tree TEXT NOT NULL, data BLOB NOT NULL
);
CREATE INDEX attempts_run ON attempts(run_id);
CREATE TABLE receipts (
 id TEXT PRIMARY KEY, digest TEXT NOT NULL, run_id TEXT NOT NULL, seq INTEGER NOT NULL
);
PRAGMA user_version=1;
`

func id(prefix string) string { return prefix + rand.Text()[:16] }
func stamp() string           { return time.Now().UTC().Format(time.RFC3339Nano) }

type store struct {
	db    *sql.DB
	owner *lockfile.Lock
	id    string
}

func openStore(dir string) (*store, error) {
	owner, err := lockfile.Acquire(filepath.Join(dir, "owner.lock"))
	if err != nil {
		return nil, fmt.Errorf("cannot acquire exclusive ownership of %s: %w", dir, err)
	}
	db, err := sql.Open("sqlite3", filepath.Join(dir, "runs.db"))
	if err != nil {
		owner.Release()
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &store{db: db, owner: owner}
	if err := s.init(); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *store) close() error { return errors.Join(s.db.Close(), s.owner.Release()) }

func (s *store) init() error {
	if _, err := s.db.Exec("PRAGMA synchronous=FULL"); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO meta VALUES (?)", id("store_")); err != nil {
			return err
		}
	case 1:
	default:
		return fmt.Errorf("unsupported run database version %d", version)
	}
	if err := tx.QueryRow("SELECT store_id FROM meta").Scan(&s.id); err != nil {
		return err
	}
	return tx.Commit()
}

type command struct{ id, digest string }

func (s *store) receipt(c command) (protocol.RunReceipt, error) {
	var r protocol.RunReceipt
	var hash string
	err := s.db.QueryRow("SELECT digest,run_id,seq FROM receipts WHERE id=?", c.id).Scan(&hash, &r.RunID, &r.Seq)
	if err == nil && c.digest != "" && hash != c.digest {
		return r, protocol.Errorf(protocol.ErrConflict, "commandId already used with different parameters")
	}
	return r, err
}

// Count escaped content without the two surrounding quotes.
func jsonSize(s string) int { return len(encode(s)) - 2 }

func encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	} // only JSON protocol structs
	return b
}

// save atomically commits the next version, including any launch intent,
// reservation and command response. A stale writer aborts the transaction.
func (s *store) save(r *protocol.Run, ev protocol.RunEvent, c command) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	b := encode(r)
	if len(b) > 960<<10 {
		return errors.New("run snapshot too large")
	}
	res, err := tx.Exec(`INSERT INTO runs(id,project_id,seq,released,summary,snapshot)
       VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET
       seq=excluded.seq,released=excluded.released,summary=excluded.summary,
       snapshot=excluded.snapshot WHERE runs.seq=excluded.seq-1`, r.ID, r.ProjectID, r.Seq, r.Released, encode(r.RunSummary), b)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("stale run version")
	}
	if _, err = tx.Exec("INSERT INTO events VALUES (?,?,?)", r.ID, r.Seq, encode(ev)); err != nil {
		return err
	}
	// Cancellation can finish several attempts in a single commit.
	for i := range r.Tasks {
		t := &r.Tasks[i]
		if t.ID != ev.TaskID && ev.Kind != protocol.MethodRunCancel {
			continue
		}
		if a := t.Attempt; a != nil {
			if _, err = tx.Exec(`INSERT INTO attempts VALUES(?,?,?,?,?,?) ON CONFLICT(id)
                DO UPDATE SET data=excluded.data`, a.ID, r.ID, t.ID, a.Worktree, a.VerifyPath, encode(a)); err != nil {
				return err
			}
		}
	}
	if c.id != "" {
		if _, err = tx.Exec("INSERT INTO receipts VALUES(?,?,?,?)", c.id, c.digest, r.ID, r.Seq); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func loadJSON[T any](row *sql.Row) (T, error) {
	var v T
	var b []byte
	if err := row.Scan(&b); err != nil {
		return v, err
	}
	err := json.Unmarshal(b, &v)
	return v, err
}

func (s *store) get(runID string) (protocol.Run, error) {
	return loadJSON[protocol.Run](s.db.QueryRow("SELECT snapshot FROM runs WHERE id=?", runID))
}

func (s *store) list(q protocol.RunQuery) (protocol.RunListResult, error) {
	result := protocol.RunListResult{Runs: []protocol.RunSummary{}}
	rows, err := s.db.Query(`SELECT rowid,summary FROM runs
        WHERE (?='' OR project_id=?) AND (?=0 OR rowid<?)
        AND (?=0 OR released=0) ORDER BY rowid DESC LIMIT 51`,
		q.ProjectID, q.ProjectID, q.Before, q.Before, q.OpenOnly)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	var last int64
	for rows.Next() {
		if len(result.Runs) == 50 {
			result.Next = last
			break
		}
		var b []byte
		if err := rows.Scan(&last, &b); err != nil {
			return result, err
		}
		var v protocol.RunSummary
		if err := json.Unmarshal(b, &v); err != nil {
			return result, err
		}
		result.Runs = append(result.Runs, v)
	}
	return result, rows.Err()
}

func (s *store) events(q protocol.RunQuery) (protocol.RunEventsResult, error) {
	result := protocol.RunEventsResult{Events: []protocol.RunEvent{}}
	if err := s.db.QueryRow("SELECT seq FROM runs WHERE id=?", q.RunID).Scan(&result.Seq); err != nil {
		return result, err
	}
	if q.AfterSeq < 0 || q.AfterSeq > result.Seq {
		return result, protocol.Errorf(protocol.ErrConflict, "invalid event cursor; reload run")
	}
	rows, err := s.db.Query("SELECT data FROM events WHERE run_id=? AND seq>? ORDER BY seq LIMIT 64", q.RunID, q.AfterSeq)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		if err := rows.Scan(&b); err != nil {
			return result, err
		}
		var ev protocol.RunEvent
		if err := json.Unmarshal(b, &ev); err != nil {
			return result, err
		}
		result.Events = append(result.Events, ev)
	}
	return result, rows.Err()
}
