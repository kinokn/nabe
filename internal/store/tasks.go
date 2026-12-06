package store

import (
	"context"
	"database/sql"
	"time"
)

type Task struct {
	ID                   int64
	Path, Status         string
	Redo                 bool
	Parameters, Log      string
	Queued, Started, End int64
	Elapsed, OutputSize  int64
	Error                string
}

func (s *Store) Queue(ctx context.Context, roots Roots, tasks []Task) ([]int64, error) {
	ids := make([]int64, 0, len(tasks))
	err := s.write(ctx, func(tx *sql.Tx) error {
		root, err := rootID(ctx, tx, roots)
		if err != nil {
			return err
		}
		now := time.Now().UnixMilli()
		for _, task := range tasks {
			row, err := tx.ExecContext(ctx, "INSERT INTO tasks(root_id,path,status,redo,parameters,queued_at) VALUES(?,?,?,?,?,?)",
				root, task.Path, "queued", task.Redo, task.Parameters, now)
			if err != nil {
				return err
			}
			id, err := row.LastInsertId()
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	return ids, err
}

func (s *Store) StartTask(ctx context.Context, id int64, log string, start time.Time) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE tasks SET status='running', log=?, started_at=? WHERE id=? AND status='queued'",
			log, start.UnixMilli(), id)
		return err
	})
}

func (s *Store) TaskParameters(ctx context.Context, id int64, params string) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE tasks SET parameters=? WHERE id=?", params, id)
		return err
	})
}

func (s *Store) FinishTask(ctx context.Context, id int64, task Task) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE tasks SET status=?, log=?, finished_at=?, elapsed_ms=?, output_size=?, error=?,
			parameters=COALESCE(NULLIF(?, ''), parameters) WHERE id=? AND status IN ('queued','running')`,
			task.Status, task.Log, task.End, task.Elapsed, task.OutputSize, task.Error, task.Parameters, id)
		return err
	})
}

// Recover is called with the batch lock held, so live jobs in another instance are left alone.
func (s *Store) Recover(ctx context.Context) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		now := time.Now().UnixMilli()
		_, err := tx.ExecContext(ctx, `UPDATE tasks SET status='interrupted', finished_at=?, elapsed_ms=CASE WHEN started_at=0 THEN 0 ELSE max(0, ?-started_at) END, error='Process exited before recording a result'
			WHERE status IN ('queued','running')`, now, now)
		return err
	})
}

const taskColumns = "id,path,status,redo,parameters,log,queued_at,started_at,finished_at,elapsed_ms,output_size,error"

func (s *Store) Latest(ctx context.Context, r Roots, prefix string) ([]Task, error) {
	where, args := subtree("path", prefix)
	return s.tasks(ctx, "SELECT "+taskColumns+" FROM tasks WHERE id IN (SELECT max(id) FROM tasks WHERE "+rootFilter+
		where+" GROUP BY path) ORDER BY id DESC LIMIT 200", append([]any{r.Source, r.Output}, args...)...)
}

func (s *Store) History(ctx context.Context, r Roots, path string) ([]Task, error) {
	return s.tasks(ctx, "SELECT "+taskColumns+" FROM tasks WHERE "+rootFilter+
		" AND path=? ORDER BY id DESC LIMIT 100", r.Source, r.Output, path)
}

func (s *Store) tasks(ctx context.Context, query string, args ...any) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.Path, &t.Status, &t.Redo, &t.Parameters, &t.Log, &t.Queued, &t.Started, &t.End, &t.Elapsed, &t.OutputSize, &t.Error); err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

func (s *Store) FinishPending(ctx context.Context, first, last int64, task Task) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE tasks SET status=?, log=CASE WHEN log='' THEN ? ELSE log END,
			finished_at=?, elapsed_ms=CASE WHEN started_at=0 THEN 0 ELSE max(0, ?-started_at) END, error=?
			WHERE id BETWEEN ? AND ? AND status IN ('queued','running')`,
			task.Status, task.Log, task.End, task.End, task.Error, first, last)
		return err
	})
}
