package directplay

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

// TestIntegrationTouchSucceededProtectsPhysicalFile checks real PostgreSQL update
// semantics, including all duplicate records and concurrent no-op row versions.
func TestIntegrationTouchSucceededProtectsPhysicalFile(t *testing.T) {
	database := newDirectPlayIntegrationDatabase(t)
	accounts := seedDirectPlayAccounts(t, database)
	source, err := accounts.LoadActiveCredentialByRole(context.Background(), models.P115AccountRoleSource)
	if err != nil {
		t.Fatal(err)
	}
	playback, err := accounts.LoadActiveCredentialByRole(context.Background(), models.P115AccountRolePlayback)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)
	old := at.Add(-time.Hour)
	fileID, pickCode := "fixture-file", "fixture-pick"
	for _, id := range []string{"sample_a", "sample_b", "other_dir", "other_file"} {
		task := models.PlaybackTransferTask{ID: id, SourceAccountID: source.Credential.AccountID, PlaybackAccountID: playback.Credential.AccountID,
			SHA1: directPlaySourceSHA1, Size: 1024, FileName: "fixture.mkv", TargetParentID: playback.TargetParentID,
			Status: models.PlaybackTransferTaskStatusSucceeded, TargetFileID: &fileID, TargetPickCode: &pickCode,
			StartedAt: old, CompletedAt: &old, LastAccessedAt: &old, CreatedAt: old, UpdatedAt: old}
		if id == "other_dir" {
			task.TargetParentID = "different"
		}
		if id == "other_file" {
			other := "another-file"
			task.TargetFileID = &other
		}
		if err := database.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}
	store := &gormTaskStore{db: database}
	touch := func(at time.Time) error {
		return store.TouchSucceeded(context.Background(), playback.Credential.AccountID, playback.TargetParentID, fileID, at)
	}
	load := func(id string) models.PlaybackTransferTask {
		t.Helper()
		var task models.PlaybackTransferTask
		if err := database.Where("id = ?", id).First(&task).Error; err != nil {
			t.Fatal(err)
		}
		return task
	}
	rowVersion := func() string {
		t.Helper()
		var value string
		if err := database.Raw("SELECT ctid::text FROM playback_transfer_tasks WHERE id = ?", "sample_b").Scan(&value).Error; err != nil {
			t.Fatal(err)
		}
		return value
	}
	if err := touch(at); err != nil {
		t.Fatal(err)
	}
	if !load("sample_b").LastAccessedAt.Equal(at) || !load("sample_a").LastAccessedAt.Equal(at) || !load("other_dir").LastAccessedAt.Equal(old) || !load("other_file").LastAccessedAt.Equal(old) {
		t.Fatal("only matching physical file records must be updated")
	}
	version := rowVersion()
	var workers sync.WaitGroup
	errorsCh := make(chan error, 8)
	for range 8 {
		workers.Add(1)
		go func() { defer workers.Done(); errorsCh <- touch(at.Add(10 * time.Second)) }()
	}
	workers.Wait()
	close(errorsCh)
	for err := range errorsCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, moment := range []time.Time{at.Add(-time.Minute), at.Add(59 * time.Second)} {
		if err := touch(moment); err != nil {
			t.Fatal(err)
		}
	}
	if rowVersion() != version {
		t.Fatal("recent or older access physically rewrote the row")
	}
	if err := touch(at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !load("sample_b").LastAccessedAt.Equal(at.Add(time.Minute)) {
		t.Fatal("window boundary failed to refresh")
	}
	version = rowVersion()
	for _, input := range []struct{ account, parent, file string }{
		{"missing", playback.TargetParentID, fileID}, {playback.Credential.AccountID, "missing", fileID}, {playback.Credential.AccountID, playback.TargetParentID, "missing"},
	} {
		if err := store.TouchSucceeded(t.Context(), input.account, input.parent, input.file, at.Add(2*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	if rowVersion() != version {
		t.Fatal("different physical file touched")
	}
	if err := database.Model(&models.PlaybackTransferTask{}).Where("id in ?", []string{"sample_a", "sample_b"}).Update("cleaned_at", at.Add(time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	if err := touch(at.Add(2 * time.Hour)); !errors.Is(err, ErrTargetUnavailable) {
		t.Fatalf("removed target accepted: %v", err)
	}
}
