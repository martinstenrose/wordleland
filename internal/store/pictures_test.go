package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"
)

func setTestPicture(t *testing.T, db *sql.DB, user int64, source, image string) Picture {
	t.Helper()
	if err := SetPicture(context.Background(), db, PlayerActor(user), user, source, "image/png", []byte(image)); err != nil {
		t.Fatalf("SetPicture: %v", err)
	}
	p, err := UserPicture(context.Background(), db, user)
	if err != nil {
		t.Fatalf("UserPicture: %v", err)
	}
	return p
}

func TestSetPictureReplacesAndNamesThePicture(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := migratedDB(t)
	user := seedUser(t, db, "reader@example.tld", false)

	if _, err := UserPicture(ctx, db, user); !errors.Is(err, ErrPictureNotFound) {
		t.Errorf("before any: %v, want ErrPictureNotFound", err)
	}
	first := setTestPicture(t, db, user, PictureUpload, "one")
	second := setTestPicture(t, db, user, PictureGravatar, "two")

	// The address is cached for good, so a new picture must have a new one.
	if first.Key == second.Key {
		t.Error("two pictures share a key")
	}
	if second.Source != PictureGravatar || time.Since(second.UpdatedAt).Abs() > time.Minute {
		t.Errorf("picture = %+v, want a Gravatar from now", second)
	}
	contentType, image, err := PictureImage(ctx, db, second.Key)
	if err != nil || contentType != "image/png" || string(image) != "two" {
		t.Errorf("PictureImage = %q, %q, %v", contentType, image, err)
	}
	if _, _, err := PictureImage(ctx, db, first.Key); !errors.Is(err, ErrPictureNotFound) {
		t.Errorf("the replaced picture: %v, want ErrPictureNotFound", err)
	}
}

func TestSetPictureUnknownUser(t *testing.T) {
	t.Parallel()

	err := SetPicture(context.Background(), migratedDB(t), SystemActor(), 9999, PictureUpload, "image/png", []byte("x"))
	if !errors.Is(err, ErrUserNotFound) {
		t.Errorf("error = %v, want ErrUserNotFound", err)
	}
}

func TestRemovePictureLogsOnlyARemoval(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := migratedDB(t)
	user := seedUser(t, db, "reader@example.tld", false)
	setTestPicture(t, db, user, PictureUpload, "one")

	for range 2 {
		if err := RemovePicture(ctx, db, PlayerActor(user), user); err != nil {
			t.Fatalf("RemovePicture: %v", err)
		}
	}
	if _, err := UserPicture(ctx, db, user); !errors.Is(err, ErrPictureNotFound) {
		t.Errorf("after removal: %v, want ErrPictureNotFound", err)
	}
	got := activityActions(t, db, SubjectUser, user)
	slices.Sort(got)
	if want := []string{ActionUserPictureChanged, ActionUserPictureRemoved}; !slices.Equal(got, want) {
		t.Errorf("logged %v, want %v", got, want)
	}
}

func TestPlayerPicturesFollowTheLogin(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := migratedDB(t)
	user := seedUser(t, db, "reader@example.tld", false)
	linked := seedPlayer(t, db, "martin")
	seedPlayer(t, db, "without-login")
	picture := setTestPicture(t, db, user, PictureUpload, "one")

	if got, err := PlayerPictures(ctx, db); err != nil || len(got) != 0 {
		t.Errorf("before linking = %v, %v; want none", got, err)
	}
	if _, err := LinkPlayer(ctx, db, SystemActor(), linked, &user); err != nil {
		t.Fatalf("LinkPlayer: %v", err)
	}
	if got, err := PlayerPictures(ctx, db); err != nil || len(got) != 1 || got[linked] != picture.Key {
		t.Errorf("after linking = %v, %v; want only %d", got, err, linked)
	}
}

func testCuts(names ...string) []PictureCut {
	var cuts []PictureCut
	for _, n := range names {
		cuts = append(cuts, PictureCut{Name: n, ContentType: "image/png", Image: []byte(n)})
	}
	return cuts
}

func TestPickingACutMakesItThePicture(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := migratedDB(t)
	user := seedUser(t, db, "reader@example.tld", false)
	other := seedUser(t, db, "other@example.tld", false)
	old := setTestPicture(t, db, user, PictureGravatar, "old")

	// A second upload's cuts stand in for the first's, not beside them.
	for _, names := range [][]string{{"left", "middle", "right"}, {"bottom", "middle", "top"}} {
		if err := HoldPictureCuts(ctx, db, user, testCuts(names...)); err != nil {
			t.Fatalf("HoldPictureCuts: %v", err)
		}
	}
	if got, err := PictureCutNames(ctx, db, user); err != nil || !slices.Equal(got, []string{"top", "middle", "bottom"}) {
		t.Errorf("cuts = %v, %v", got, err)
	}
	if got, _ := UserPicture(ctx, db, user); got.Key != old.Key {
		t.Error("holding cuts changed the picture in use")
	}

	// Somebody else's cuts are not there to be seen or picked.
	if _, err := HeldPictureCut(ctx, db, other, "top"); !errors.Is(err, ErrPictureNotFound) {
		t.Errorf("another login's cut: %v, want ErrPictureNotFound", err)
	}
	if err := PickPictureCut(ctx, db, PlayerActor(other), other, "top"); !errors.Is(err, ErrPictureNotFound) {
		t.Errorf("picking another login's cut: %v, want ErrPictureNotFound", err)
	}

	if err := PickPictureCut(ctx, db, PlayerActor(user), user, "top"); err != nil {
		t.Fatalf("PickPictureCut: %v", err)
	}
	got, err := UserPicture(ctx, db, user)
	if err != nil || got.Source != PictureUpload {
		t.Fatalf("picture = %+v, %v", got, err)
	}
	if _, image, _ := PictureImage(ctx, db, got.Key); string(image) != "top" {
		t.Errorf("image = %q, want the cut picked", image)
	}
	if left, _ := PictureCutNames(ctx, db, user); len(left) != 0 {
		t.Errorf("cuts left behind: %v", left)
	}
}

func TestCutsNobodyPicksExpire(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	db := migratedDB(t)
	stale := seedUser(t, db, "stale@example.tld", false)
	fresh := seedUser(t, db, "fresh@example.tld", false)
	for _, user := range []int64{stale, fresh} {
		if err := HoldPictureCuts(ctx, db, user, testCuts("top", "middle", "bottom")); err != nil {
			t.Fatalf("HoldPictureCuts: %v", err)
		}
	}
	if _, err := db.Exec(`UPDATE picture_cuts SET expires_at = ? WHERE user_id = ?`, time.Now().Add(-time.Minute), stale); err != nil {
		t.Fatal(err)
	}

	// Gone at once, and not only when the sweep has run.
	if got, _ := PictureCutNames(ctx, db, stale); len(got) != 0 {
		t.Errorf("expired cuts are offered: %v", got)
	}
	if err := PickPictureCut(ctx, db, PlayerActor(stale), stale, "top"); !errors.Is(err, ErrPictureNotFound) {
		t.Errorf("picking an expired cut: %v, want ErrPictureNotFound", err)
	}
	if n, err := DeleteExpiredPictureCuts(ctx, db); err != nil || n != 3 {
		t.Errorf("swept %d, %v; want the 3 that expired", n, err)
	}
	if got, _ := PictureCutNames(ctx, db, fresh); len(got) != 3 {
		t.Errorf("the sweep took cuts still waiting: %v left", got)
	}
}

func TestDeletingAUserDeletesTheirPictures(t *testing.T) {
	t.Parallel()

	db := migratedDB(t)
	// As the system: a user who did something is held by the log of it.
	user := seedUser(t, db, "reader@example.tld", false)
	if err := SetPicture(context.Background(), db, SystemActor(), user, PictureUpload, "image/png", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := HoldPictureCuts(context.Background(), db, user, testCuts("top")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM users WHERE id = ?`, user); err != nil {
		t.Fatalf("delete user: %v", err)
	}
	var left int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM pictures) + (SELECT count(*) FROM picture_cuts)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d rows left, %v", left, err)
	}
}
