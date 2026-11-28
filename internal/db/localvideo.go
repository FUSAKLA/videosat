package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Statuses of a locally stored video.
const (
	LocalQueued      = "queued"
	LocalDownloading = "downloading"
	LocalDone        = "done"
	LocalFailed      = "failed"
)

// LocalVideo is one video to store locally: a film (EpisodeID nil) or an episode of a series.
type LocalVideo struct {
	ID        int64
	TitleID   int64
	EpisodeID *int64
	Status    string
	File      string
	Bytes     int64
	Total     int64
	Error     string
	SourceURL string // the page of the recording on the original site
}

// SetDownload switches the downloading of a title on or off. Switching on queues every video of the title
// (and queues the failed ones again); switching off drops what is queued, running or failed.
// The finished files stay until DeleteLocal.
func (s *Store) SetDownload(ctx context.Context, titleID int64, on bool) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		var typ string
		if err := tx.QueryRowContext(ctx, `SELECT type FROM titles WHERE id = ?`, titleID).Scan(&typ); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE titles SET download = ? WHERE id = ?`, on, titleID); err != nil {
			return err
		}
		if !on {
			_, err := tx.ExecContext(ctx, `DELETE FROM local_videos WHERE title_id = ? AND status <> 'done'`, titleID)
			return err
		}
		if err := queueVideos(ctx, tx, titleID, typ); err != nil {
			return err
		}
		ts := now()
		_, err := tx.ExecContext(ctx, `UPDATE local_videos SET status = 'queued', error = NULL, updated_at = ? WHERE title_id = ? AND status = 'failed'`, ts, titleID)
		return err
	})
}

// queueVideos queues every video of the title that is not in the list yet (a film needs a link).
func queueVideos(ctx context.Context, tx *sql.Tx, titleID int64, typ string) error {
	ts := now()
	if typ == "series" {
		_, err := tx.ExecContext(ctx, `INSERT INTO local_videos(title_id, episode_id, status, updated_at)
			SELECT ?, e.id, 'queued', ? FROM episodes e JOIN seasons se ON se.id = e.season_id WHERE se.title_id = ? AND e.url NOT LIKE 'missing:%' ORDER BY se.number, e.number
			ON CONFLICT DO NOTHING`, titleID, ts, titleID)
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO local_videos(title_id, status, updated_at)
		SELECT id, 'queued', ? FROM titles WHERE id = ? AND url IS NOT NULL ON CONFLICT DO NOTHING`, ts, titleID)
	return err
}

// syncDownloads queues the videos that a title with the download switched on got since (new episodes, a link of a film that
// had none). It is called after every change of a title or of its episodes.
func syncDownloads(ctx context.Context, tx *sql.Tx, titleID int64) error {
	var typ string
	var on bool
	if err := tx.QueryRowContext(ctx, `SELECT type, download FROM titles WHERE id = ?`, titleID).Scan(&typ, &on); errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if !on {
		return nil
	}
	return queueVideos(ctx, tx, titleID, typ)
}

// relinkedVideo is called when the link of a film (episodeID 0) or of an episode changed: what was stored or is being stored for it is of
// the old recording. Its file goes to the trash (the downloader deletes it), the row is dropped (a download that runs finds it gone and
// throws its file away), and a title with the download on queues the video again under a new id (so no part of the old one is resumed).
func relinkedVideo(ctx context.Context, tx *sql.Tx, titleID, episodeID int64) error {
	q, args := `SELECT id, file FROM local_videos WHERE title_id = ? AND episode_id IS NULL`, []any{titleID}
	if episodeID != 0 {
		q, args = `SELECT id, file FROM local_videos WHERE episode_id = ?`, []any{episodeID}
	}
	var id int64
	var file sql.NullString
	if err := tx.QueryRowContext(ctx, q, args...).Scan(&id, &file); errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if file.String != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO local_trash(file) VALUES (?) ON CONFLICT DO NOTHING`, file.String); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM local_videos WHERE id = ?`, id); err != nil {
		return err
	}
	return syncDownloads(ctx, tx, titleID)
}

// TakeTrash returns the stored videos that no longer belong to a title and forgets them (the caller deletes the files).
func (s *Store) TakeTrash(ctx context.Context) ([]string, error) {
	var files []string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT file FROM local_trash`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var f string
			if err := rows.Scan(&f); err != nil {
				rows.Close()
				return err
			}
			files = append(files, f)
		}
		rows.Close()
		_, err = tx.ExecContext(ctx, `DELETE FROM local_trash`)
		return err
	})
	return files, err
}

// ActiveLocalIDs are the ids of the videos that are queued or downloading (their unfinished parts are kept, others can go).
func (s *Store) ActiveLocalIDs(ctx context.Context) (map[int64]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM local_videos WHERE status IN ('queued', 'downloading')`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// DeleteLocal forgets the finished videos of a title and returns their files so the caller can remove them.
func (s *Store) DeleteLocal(ctx context.Context, titleID int64) ([]string, error) {
	var files []string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT file FROM local_videos WHERE title_id = ? AND file IS NOT NULL`, titleID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var f string
			if err := rows.Scan(&f); err != nil {
				rows.Close()
				return err
			}
			files = append(files, f)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM local_videos WHERE title_id = ?`, titleID)
		return err
	})
	return files, err
}

// NextLocal takes the oldest queued video and marks it as downloading; ErrNotFound when the queue is empty.
func (s *Store) NextLocal(ctx context.Context) (*LocalVideo, error) {
	var v LocalVideo
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var ep sql.NullInt64
		var file, errText sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT lv.id, lv.title_id, lv.episode_id, lv.file, lv.bytes, lv.total, lv.error,
				COALESCE(e.url, t.url, '')
			FROM local_videos lv JOIN titles t ON t.id = lv.title_id LEFT JOIN episodes e ON e.id = lv.episode_id
			WHERE lv.status = 'queued' ORDER BY lv.id LIMIT 1`).
			Scan(&v.ID, &v.TitleID, &ep, &file, &v.Bytes, &v.Total, &errText, &v.SourceURL)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if ep.Valid {
			v.EpisodeID = &ep.Int64
		}
		v.File, v.Error, v.Status = file.String, errText.String, LocalDownloading
		_, err = tx.ExecContext(ctx, `UPDATE local_videos SET status = 'downloading', updated_at = ? WHERE id = ?`, now(), v.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// UnsizedLocal returns the queued videos whose size is not known yet (with the address of their page), oldest first.
func (s *Store) UnsizedLocal(ctx context.Context, limit int) ([]LocalVideo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT lv.id, lv.title_id, COALESCE(e.url, t.url, '')
		FROM local_videos lv JOIN titles t ON t.id = lv.title_id LEFT JOIN episodes e ON e.id = lv.episode_id
		WHERE lv.status = 'queued' AND lv.total = 0 ORDER BY lv.id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LocalVideo
	for rows.Next() {
		v := LocalVideo{Status: LocalQueued}
		if err := rows.Scan(&v.ID, &v.TitleID, &v.SourceURL); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// LocalSize stores the size of a video that is still waiting in the queue (it only fills in an unknown size).
func (s *Store) LocalSize(ctx context.Context, id, total int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE local_videos SET total = ? WHERE id = ? AND status = 'queued' AND total = 0`, total, id)
	return err
}

// RequeueInterrupted puts the videos that were downloading when the server stopped back to the queue.
func (s *Store) RequeueInterrupted(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE local_videos SET status = 'queued', updated_at = ? WHERE status = 'downloading'`, now())
	return err
}

// LocalProgress stores how much of the video is downloaded and under which file it is being written.
// ErrNotFound means the download was cancelled (or the title deleted) meanwhile and should stop.
func (s *Store) LocalProgress(ctx context.Context, id int64, file string, bytes, total int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE local_videos SET file = NULLIF(?, ''), bytes = ?, total = ?, updated_at = ? WHERE id = ? AND status = 'downloading'`,
		file, bytes, total, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// LocalRequeue puts a download that was paused back to the queue (the unfinished file stays and the download resumes).
func (s *Store) LocalRequeue(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE local_videos SET status = 'queued', updated_at = ? WHERE id = ? AND status = 'downloading'`, now(), id)
	return err
}

// LocalDone marks the video as stored; ErrNotFound when it was cancelled meanwhile.
func (s *Store) LocalDone(ctx context.Context, id int64, file string, bytes int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE local_videos SET status = 'done', file = ?, bytes = ?, total = ?, error = NULL, updated_at = ? WHERE id = ? AND status = 'downloading'`,
		file, bytes, bytes, now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound // cancelled or the title deleted while it was downloading
	}
	return nil
}

// LocalFailed marks the video as failed with a reason; the title keeps working through the link to the original.
func (s *Store) LocalFailed(ctx context.Context, id int64, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE local_videos SET status = 'failed', file = NULL, bytes = 0, error = ?, updated_at = ? WHERE id = ?`, reason, now(), id)
	return err
}

// LocalFileExists reports whether a finished video is stored under the file name (only those are served).
func (s *Store) LocalFileExists(ctx context.Context, file string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM local_videos WHERE file = ? AND status = 'done'`, file).Scan(&n)
	return n > 0, err
}

// LocalBytes is the space taken by finished videos and the part already downloaded of the running ones.
func (s *Store) LocalBytes(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(bytes), 0) FROM local_videos WHERE status IN ('done','downloading')`).Scan(&n)
	return n, err
}

// ListLocal returns the videos of a title in the order of the queue.
func (s *Store) ListLocal(ctx context.Context, titleID int64) ([]LocalVideo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title_id, episode_id, status, COALESCE(file,''), bytes, total, COALESCE(error,'')
		FROM local_videos WHERE title_id = ? ORDER BY id`, titleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LocalVideo
	for rows.Next() {
		var v LocalVideo
		var ep sql.NullInt64
		if err := rows.Scan(&v.ID, &v.TitleID, &ep, &v.Status, &v.File, &v.Bytes, &v.Total, &v.Error); err != nil {
			return nil, err
		}
		if ep.Valid {
			v.EpisodeID = &ep.Int64
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// LocalFile returns the stored file of a film (episodeID 0) or an episode; empty when it is not stored (yet).
func (s *Store) LocalFile(ctx context.Context, titleID, episodeID int64) (string, error) {
	var f sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT file FROM local_videos
		WHERE title_id = ? AND COALESCE(episode_id, 0) = ? AND status = 'done'`, titleID, episodeID).Scan(&f)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return f.String, err
}

// LocalRow is a video in the list of the downloads.
type LocalRow struct {
	LocalVideo
	TitleName string
	Label     string // "1. řada, díl 3" for an episode, empty for a film
	UpdatedAt string
}

// ListAllLocal returns every video known to the downloader: the running one first, then the queued, failed and finished.
func (s *Store) ListAllLocal(ctx context.Context) ([]LocalRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT lv.id, lv.title_id, lv.episode_id, lv.status, COALESCE(lv.file,''), lv.bytes, lv.total, COALESCE(lv.error,''),
			t.name, COALESCE(se.number, 0), COALESCE(e.number, 0), lv.updated_at
		FROM local_videos lv JOIN titles t ON t.id = lv.title_id
		LEFT JOIN episodes e ON e.id = lv.episode_id LEFT JOIN seasons se ON se.id = e.season_id
		ORDER BY CASE lv.status WHEN 'downloading' THEN 0 WHEN 'queued' THEN 1 WHEN 'failed' THEN 2 ELSE 3 END, lv.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LocalRow
	for rows.Next() {
		var r LocalRow
		var ep sql.NullInt64
		var season, number int
		if err := rows.Scan(&r.ID, &r.TitleID, &ep, &r.Status, &r.File, &r.Bytes, &r.Total, &r.Error, &r.TitleName, &season, &number, &r.UpdatedAt); err != nil {
			return nil, err
		}
		if ep.Valid {
			r.EpisodeID = &ep.Int64
			r.Label = fmt.Sprintf("%d. řada, díl %d", season, number)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LocalSummary counts the videos of one title by their state.
type LocalSummary struct{ Total, Done, Failed int }

// LocalSummaries returns the counts for every title that has a video in the downloader.
func (s *Store) LocalSummaries(ctx context.Context) (map[int64]LocalSummary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT title_id, COUNT(*), COALESCE(SUM(status = 'done'), 0), COALESCE(SUM(status = 'failed'), 0)
		FROM local_videos GROUP BY title_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]LocalSummary{}
	for rows.Next() {
		var id int64
		var l LocalSummary
		if err := rows.Scan(&id, &l.Total, &l.Done, &l.Failed); err != nil {
			return nil, err
		}
		out[id] = l
	}
	return out, rows.Err()
}

// DeleteAllLocal forgets every stored video, switches the downloading of all titles off and returns the files to remove.
func (s *Store) DeleteAllLocal(ctx context.Context) ([]string, error) {
	var files []string
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT file FROM local_videos WHERE file IS NOT NULL`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var f string
			if err := rows.Scan(&f); err != nil {
				rows.Close()
				return err
			}
			files = append(files, f)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM local_videos`); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE titles SET download = 0 WHERE download <> 0`)
		return err
	})
	return files, err
}

// DownloadOn reports whether the owner switched the downloading of the title on.
func (s *Store) DownloadOn(ctx context.Context, titleID int64) (bool, error) {
	var on bool
	err := s.db.QueryRowContext(ctx, `SELECT download FROM titles WHERE id = ?`, titleID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return on, err
}

// AttachLocal records a video file that was put into the video directory by hand (not by the downloader) as the finished local
// video of an episode (episodeID > 0) or of a film (episodeID = 0, the title must not be a series). A video the episode or the
// film already had is replaced; its file is returned so the caller can remove it. The link to the original stays as it is.
func (s *Store) AttachLocal(ctx context.Context, titleID, episodeID int64, file string, bytes int64) (replaced string, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		var typ string
		if err := tx.QueryRowContext(ctx, `SELECT type FROM titles WHERE id = ?`, titleID).Scan(&typ); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		where, args := `title_id = ? AND episode_id IS NULL`, []any{titleID}
		if episodeID > 0 {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM episodes e JOIN seasons se ON se.id = e.season_id WHERE e.id = ? AND se.title_id = ?`, episodeID, titleID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return ErrNotFound
			}
			where, args = `episode_id = ?`, []any{episodeID}
		} else if typ == "series" {
			return errors.New("a series has its videos on the episodes")
		}
		var id int64
		var old sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT id, file FROM local_videos WHERE `+where, args...).Scan(&id, &old)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			var ep any
			if episodeID > 0 {
				ep = episodeID
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO local_videos(title_id, episode_id, status, file, bytes, total, updated_at) VALUES (?,?,?,?,?,?,?)`,
				titleID, ep, LocalDone, file, bytes, bytes, now())
			return err
		case err != nil:
			return err
		}
		replaced = old.String
		_, err = tx.ExecContext(ctx, `UPDATE local_videos SET status = 'done', file = ?, bytes = ?, total = ?, error = NULL, updated_at = ? WHERE id = ?`, file, bytes, bytes, now(), id)
		return err
	})
	return replaced, err
}

// EpisodeTitleID returns the title an episode belongs to.
func (s *Store) EpisodeTitleID(ctx context.Context, episodeID int64) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT se.title_id FROM episodes e JOIN seasons se ON se.id = e.season_id WHERE e.id = ?`, episodeID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}
