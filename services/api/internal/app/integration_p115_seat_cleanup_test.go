package app

import (
	"context"
	"strings"
	"testing"
	"time"

	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/p115ops"
)

type seatCleanupFixture struct {
	parent   string
	fileID   string
	onSearch func()
	onDelete func()
	deleted  int
}

func (f *seatCleanupFixture) LoadCleanupCredential(_ context.Context, id string) (p115account.ActiveAccountCredential, error) {
	return p115account.ActiveAccountCredential{TargetParentID: f.parent, Credential: p115integration.Credential{AccountID: id}}, nil
}
func (*seatCleanupFixture) PlaybackAccountBusy(context.Context, p115account.ActiveAccountCredential) (bool, error) {
	return false, nil
}
func (*seatCleanupFixture) ReportRuntimeHealth(context.Context, p115account.ActiveAccountCredential, p115account.RuntimeHealthOutcome) error {
	return nil
}
func (f *seatCleanupFixture) SearchBySHA1(_ context.Context, _ p115integration.Credential, q p115integration.FileQuery) ([]p115integration.File, error) {
	if f.onSearch != nil {
		f.onSearch()
	}
	return []p115integration.File{{ID: f.fileID, ParentID: q.ParentID, Size: q.Size, SHA1: q.SHA1}}, nil
}
func (f *seatCleanupFixture) DeleteFile(_ context.Context, _ p115integration.Credential, _ string) error {
	f.deleted++
	if f.onDelete != nil {
		f.onDelete()
	}
	return nil
}

// 同一目标有多条任务时按文件统计容量，验证取链先写和清理先锁两种顺序。
func TestIntegrationP115SeatCleanup(t *testing.T) {
	h := newIntegrationHarness(t)
	ctx := context.Background()
	source := integrationP115Account("source-cleanup", models.P115AccountRoleSource, "cipher-source", "601")
	if err := h.database.Create(&source).Error; err != nil {
		t.Fatal(err)
	}
	account := seedIntegrationAdminPlaybackAccount(t, h, "seat-cleanup", "602", true)
	if err := h.database.Model(&account).UpdateColumn("cleanup_capacity_gb", 200).Error; err != nil {
		t.Fatal(err)
	}
	f := &seatCleanupFixture{parent: *account.TargetParentID, fileID: "target"}
	service := p115ops.NewCleanupService(f, f)
	old := time.Now().Add(-48 * time.Hour)
	const size = int64(210) << 30
	pick := "fixture"
	for id, parent := range map[string]string{"old": f.parent, "recent": f.parent, "another": "other"} {
		task := models.PlaybackTransferTask{ID: id, SourceAccountID: source.ID, PlaybackAccountID: account.ID, SHA1: strings.Repeat("A", 40), Size: size, FileName: "fixture", TargetParentID: parent, Status: models.PlaybackTransferTaskStatusSucceeded, TargetFileID: &f.fileID, TargetPickCode: &pick, StartedAt: old, CompletedAt: &old, LastAccessedAt: &old}
		if err := h.database.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}
	touch := func(at time.Time) {
		t.Helper()
		if err := h.database.Model(&models.PlaybackTransferTask{}).Where("id=?", "recent").UpdateColumn("last_accessed_at", at).Error; err != nil {
			t.Fatal(err)
		}
	}
	assertUsage := func(parent string, expected int64) {
		t.Helper()
		n, err := p115ops.TransferUsageReader()(ctx, account.ID, parent)
		if err != nil || n != expected {
			t.Fatalf("physical usage=%d want=%d err=%v", n, expected, err)
		}
	}
	touch(time.Now())
	assertUsage(f.parent, size)
	service.Run(ctx)
	if f.deleted != 0 {
		t.Fatal("deleted a file with a recent duplicate")
	}
	touch(old)
	f.onSearch = func() { touch(time.Now()) }
	service.Run(ctx)
	if f.deleted != 0 {
		t.Fatal("deleted a file touched during lookup")
	}
	assertUsage(f.parent, size)
	touch(old)
	f.onSearch = nil
	f.onDelete = func() {
		// 另一个连接模拟取链时的行锁请求。删除期间必须保护同目录的两条记录。
		var ids []string
		if err := h.database.Raw("SELECT id FROM playback_transfer_tasks WHERE target_file_id=? ORDER BY id FOR UPDATE SKIP LOCKED", f.fileID).Scan(&ids).Error; err != nil {
			t.Fatal(err)
		}
		if len(ids) != 1 || ids[0] != "another" {
			t.Fatalf("unexpected unlocked rows: %v", ids)
		}
	}
	service.Run(ctx)
	if f.deleted != 1 {
		t.Fatalf("deletes=%d", f.deleted)
	}
	assertUsage(f.parent, 0)
	assertUsage("other", size)
}
