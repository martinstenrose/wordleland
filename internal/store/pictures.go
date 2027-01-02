package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Where a picture came from, matching the CHECK on pictures.
const (
	PictureUpload   = "upload"
	PictureGravatar = "gravatar"
)

// PictureCutLifetime is how long the cuts of an upload wait for one to be
// picked. The sweep that deletes them runs every quarter of an hour, so none
// is held longer than an hour.
const PictureCutLifetime = 45 * time.Minute

// ErrPictureNotFound means no such picture, or a login without one.
var ErrPictureNotFound = errors.New("picture not found")

// Picture describes a login's picture without carrying it.
type Picture struct {
	// Key names the picture at /pictures/{key}, and changes when it does.
	Key       string
	Source    string
	UpdatedAt time.Time
}

// PictureCut is one square an upload could become.
type PictureCut struct {
	Name        string
	ContentType string
	Image       []byte
}

// SetPicture gives a login a picture, replacing the one it had and dropping
// any cuts still waiting.
func SetPicture(ctx context.Context, db *sql.DB, actor Actor, userID int64, source, contentType string, image []byte) error {
	return InTx(ctx, db, func(tx *sql.Tx) error {
		return setPicture(ctx, tx, actor, userID, source, contentType, image)
	})
}

func setPicture(ctx context.Context, tx *sql.Tx, actor Actor, userID int64, source, contentType string, image []byte) error {
	if _, err := UserByID(ctx, tx, userID); err != nil {
		return err
	}
	sum := sha256.Sum256(image)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO pictures (user_id, source, key, content_type, image) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET
			source = excluded.source, key = excluded.key,
			content_type = excluded.content_type, image = excluded.image,
			updated_at = CURRENT_TIMESTAMP`,
		userID, source, hex.EncodeToString(sum[:16]), contentType, image); err != nil {
		return fmt.Errorf("set picture: %w", err)
	}
	if err := dropPictureCuts(ctx, tx, userID); err != nil {
		return err
	}
	return LogActivity(ctx, tx, actor, ActionUserPictureChanged, SubjectUser, &userID,
		map[string]any{"source": source})
}

// RemovePicture takes a login's picture away. Removing none is not an error,
// and is not logged either: nothing happened.
func RemovePicture(ctx context.Context, db *sql.DB, actor Actor, userID int64) error {
	return InTx(ctx, db, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM pictures WHERE user_id = ?`, userID)
		if err != nil {
			return fmt.Errorf("remove picture: %w", err)
		}
		if affected, _ := res.RowsAffected(); affected == 0 {
			return nil
		}
		return LogActivity(ctx, tx, actor, ActionUserPictureRemoved, SubjectUser, &userID, nil)
	})
}

// UserPicture describes a login's picture.
func UserPicture(ctx context.Context, q Querier, userID int64) (Picture, error) {
	var p Picture
	err := q.QueryRowContext(ctx,
		`SELECT key, source, updated_at FROM pictures WHERE user_id = ?`, userID).
		Scan(&p.Key, &p.Source, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Picture{}, ErrPictureNotFound
	}
	if err != nil {
		return Picture{}, fmt.Errorf("read picture: %w", err)
	}
	return p, nil
}

// PlayerPictures maps each player who has a picture, by id, to its key. One
// read for a whole roster, rather than one for each row of it.
func PlayerPictures(ctx context.Context, q Querier) (map[int64]string, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT p.id, i.key FROM players p JOIN pictures i ON i.user_id = p.user_id`)
	if err != nil {
		return nil, fmt.Errorf("list player pictures: %w", err)
	}
	defer rows.Close()

	keys := map[int64]string{}
	for rows.Next() {
		var (
			id  int64
			key string
		)
		if err := rows.Scan(&id, &key); err != nil {
			return nil, fmt.Errorf("scan player picture: %w", err)
		}
		keys[id] = key
	}
	return keys, rows.Err()
}

// PictureImage reads the picture itself.
func PictureImage(ctx context.Context, q Querier, key string) (contentType string, image []byte, err error) {
	err = q.QueryRowContext(ctx,
		`SELECT content_type, image FROM pictures WHERE key = ? LIMIT 1`, key).Scan(&contentType, &image)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, ErrPictureNotFound
	}
	if err != nil {
		return "", nil, fmt.Errorf("read picture image: %w", err)
	}
	return contentType, image, nil
}

// HoldPictureCuts keeps the cuts of an upload until one is picked, in place of
// any from an earlier upload. The picture in use is untouched.
func HoldPictureCuts(ctx context.Context, db *sql.DB, userID int64, cuts []PictureCut) error {
	expires := time.Now().Add(PictureCutLifetime)
	return InTx(ctx, db, func(tx *sql.Tx) error {
		if err := dropPictureCuts(ctx, tx, userID); err != nil {
			return err
		}
		for _, c := range cuts {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO picture_cuts (user_id, cut, content_type, image, expires_at)
				VALUES (?, ?, ?, ?, ?)`, userID, c.Name, c.ContentType, c.Image, expires); err != nil {
				return fmt.Errorf("hold picture cut: %w", err)
			}
		}
		return nil
	})
}

// PictureCutNames lists the cuts waiting for a login, from the top or the left.
func PictureCutNames(ctx context.Context, q Querier, userID int64) ([]string, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT cut FROM picture_cuts WHERE user_id = ? AND expires_at > ?
		ORDER BY CASE cut WHEN 'top' THEN 0 WHEN 'left' THEN 0 WHEN 'middle' THEN 1 ELSE 2 END`,
		userID, time.Now())
	if err != nil {
		return nil, fmt.Errorf("list picture cuts: %w", err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scan picture cut: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// HeldPictureCut reads one of a login's own waiting cuts.
func HeldPictureCut(ctx context.Context, q Querier, userID int64, name string) (PictureCut, error) {
	c := PictureCut{Name: name}
	err := q.QueryRowContext(ctx, `
		SELECT content_type, image FROM picture_cuts
		WHERE user_id = ? AND cut = ? AND expires_at > ?`, userID, name, time.Now()).
		Scan(&c.ContentType, &c.Image)
	if errors.Is(err, sql.ErrNoRows) {
		return PictureCut{}, ErrPictureNotFound
	}
	if err != nil {
		return PictureCut{}, fmt.Errorf("read picture cut: %w", err)
	}
	return c, nil
}

// PickPictureCut makes one of a login's waiting cuts its picture.
func PickPictureCut(ctx context.Context, db *sql.DB, actor Actor, userID int64, name string) error {
	return InTx(ctx, db, func(tx *sql.Tx) error {
		c, err := HeldPictureCut(ctx, tx, userID, name)
		if err != nil {
			return err
		}
		return setPicture(ctx, tx, actor, userID, PictureUpload, c.ContentType, c.Image)
	})
}

// DeleteExpiredPictureCuts removes the cuts nobody came back to, returning
// how many. Called on a schedule by the janitor in cmd/wordleland.
func DeleteExpiredPictureCuts(ctx context.Context, q Querier) (int64, error) {
	res, err := q.ExecContext(ctx, `DELETE FROM picture_cuts WHERE expires_at <= ?`, time.Now())
	if err != nil {
		return 0, fmt.Errorf("delete expired picture cuts: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("delete expired picture cuts: %w", err)
	}
	return n, nil
}

func dropPictureCuts(ctx context.Context, q Querier, userID int64) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM picture_cuts WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("drop picture cuts: %w", err)
	}
	return nil
}
