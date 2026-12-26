package resourcepoints

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/security/secretbox"
	"github.com/konghang/ember/backend/internal/services/permission"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrForbidden   = errors.New("无权处理该投稿")
	ErrNotFound    = errors.New("投稿不存在")
	ErrConflict    = errors.New("投稿状态已变化，请刷新后重试")
	ErrInvalid     = errors.New("请检查投稿信息或操作参数")
	ErrUnavailable = errors.New("暂时无法处理投稿，请稍后重试")
	ErrRateLimit   = errors.New("操作过于频繁，请稍后重试")
	ErrBinding     = errors.New("请先绑定有效的会员账号或重新发起投稿")
	ErrDuplicate   = errors.New("该分享已投稿")
	ErrShare       = errors.New("无法验证分享，请检查链接和提取码或稍后重试")
	ErrQuota       = errors.New("今日投稿次数已用完")
	ErrPoints      = errors.New("基础积分已调整，请刷新后重新确认")
	ErrDisabled    = errors.New("投稿暂未开放")
)

type ShareProvider interface {
	List(context.Context, p115.Share) ([]p115.ShareItem, error)
	Receive(context.Context, p115.Credential, p115.Share, string, []p115.ShareItem, func(context.Context) error) error
}

type Service struct {
	libraries LibraryPolicy
	notifier  Notifier
	db        *gorm.DB
	client    ShareProvider
	source    func(context.Context) (string, p115.Credential, error)
	settings  func(context.Context) (config.ResourceSubmissionSettings, error)
	loc       *time.Location
	box       *secretbox.Box
	flights   singleflight.Group
	recent    sync.Map
	slots     chan struct{}
}

func New(database *gorm.DB, key string, loc *time.Location, client ShareProvider, source func(context.Context) (string, p115.Credential, error)) *Service {
	box, _ := secretbox.NewDerived(key, "resource-submission")
	return &Service{db: database, client: client, source: source, loc: loc, box: box, settings: config.NewConfigService().ResourceSubmission, slots: make(chan struct{}, 4)}
}

type Input struct {
	ShareText  string `json:"shareText"`
	Password   string `json:"password"`
	Title      string `json:"title"`
	MediaType  string `json:"mediaType"`
	TmdbID     *int64 `json:"tmdbId"`
	Note       string `json:"note"`
	BasePoints int    `json:"basePoints"`
}

type Member struct {
	UserID     string
	TelegramID int64
}

func canReview(actor *models.User, ownerID string) bool {
	return actor != nil && actor.IsActive && actor.ID != ownerID && permission.Allows(actor.Role, actor.IsOperator, "submission.review")
}

// Bot 操作同时匹配当前绑定和确认草稿中的会员，避免换绑后归属漂移。
func memberID(db *gorm.DB, m Member) (string, error) {
	query := db.Model(&models.User{}).Where("is_active AND role = ?", "user")
	if m.TelegramID > 0 {
		query = query.Where("telegram_id = ?", m.TelegramID)
	} else if m.UserID == "" {
		return "", ErrForbidden
	}
	if m.UserID != "" {
		query = query.Where("id = ?", m.UserID)
	}
	var u models.User
	err := query.Select("id").Take(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if m.TelegramID > 0 {
			return "", ErrBinding
		}
		return "", ErrForbidden
	}
	return u.ID, err
}

func (s *Service) decrypt(row *models.ResourceSubmission) (p115.Share, error) {
	if s.box == nil {
		return p115.Share{}, ErrUnavailable
	}
	plain, err := s.box.Decrypt(row.ShareCiphertext)
	var share p115.Share
	if err != nil || json.Unmarshal([]byte(plain), &share) != nil {
		return p115.Share{}, ErrUnavailable
	}
	return share, nil
}

func (s *Service) list(ctx context.Context, share p115.Share) ([]p115.ShareItem, error) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return nil, ErrRateLimit
	}
	items, err := s.client.List(ctx, share)
	if err != nil || len(items) == 0 {
		return nil, ErrShare
	}
	return items, nil
}

// 合并同一人的重复确认。失败请求也计入短时限频，其他人不能复用本次凭据。
func (s *Service) validateShare(ctx context.Context, id string, share p115.Share) ([]models.SubmissionItem, error) {
	key := fmt.Sprintf("%s:%x", id, sha256.Sum256([]byte(share.Code+":"+share.Password)))
	result, err, _ := s.flights.Do(key, func() (any, error) {
		if _, busy := s.recent.LoadOrStore(id, true); busy {
			return nil, ErrRateLimit
		}
		time.AfterFunc(2*time.Second, func() { s.recent.Delete(id) })
		items, err := s.list(ctx, share)
		if err != nil {
			return nil, err
		}
		snapshot := make([]models.SubmissionItem, len(items))
		for i, item := range items {
			snapshot[i] = models.SubmissionItem(item)
		}
		return snapshot, nil
	})
	if err != nil {
		return nil, err
	}
	return result.([]models.SubmissionItem), nil
}

func (s *Service) remaining(db *gorm.DB, id string, limit int, now time.Time) (int, error) {
	y, m, d := now.In(s.loc).Date()
	start := time.Date(y, m, d, 0, 0, 0, 0, s.loc)
	var n int64
	err := db.Model(&models.ResourceSubmission{}).Where("user_id=? AND created_at>=? AND created_at<?", id, start, start.AddDate(0, 0, 1)).Count(&n).Error
	return max(0, limit-int(n)), err
}

func checkTerms(cfg config.ResourceSubmissionSettings, points int) error {
	if !cfg.Enabled {
		return ErrDisabled
	}
	if points != cfg.BasePoints {
		return ErrPoints
	}
	return nil
}

// normalize 使用同一套文字和凭据边界，Bot 允许省略名称和类型。
func (in *Input) normalize(m Member) (p115.Share, error) {
	in.Title = strings.TrimSpace(in.Title)
	in.Note = strings.TrimSpace(in.Note)
	if m.TelegramID > 0 && m.UserID == "" {
		return p115.Share{}, ErrBinding
	}
	if m.TelegramID > 0 && in.MediaType == "" {
		in.MediaType = "other"
	}
	if (m.TelegramID == 0 && in.Title == "") || utf8.RuneCountInString(in.Title) > 200 || utf8.RuneCountInString(in.Note) > 500 ||
		!safeReviewText(in.Title) || !safeReviewText(in.Note) || utf8.RuneCountInString(in.ShareText) > 4096 ||
		(in.MediaType != "movie" && in.MediaType != "tv" && in.MediaType != "other") || (in.TmdbID != nil && *in.TmdbID <= 0) {
		return p115.Share{}, ErrInvalid
	}
	share, err := p115.ParseShare(in.ShareText, in.Password)
	if err != nil {
		return p115.Share{}, ErrInvalid
	}
	return share, nil
}

// Submit 先按会员和分享标识排除无效请求，外部读取期间不持有数据库锁。
func (s *Service) Submit(ctx context.Context, m Member, in Input) (*View, error) {
	share, err := in.normalize(m)
	if err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	id, err := memberID(db, m)
	if err != nil {
		return nil, err
	}
	cfg, err := s.settings(ctx)
	if err != nil || s.box == nil {
		return nil, ErrUnavailable
	}
	if err = checkTerms(cfg, in.BasePoints); err != nil {
		return nil, err
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(share.Code)))
	var exists int64
	if err = db.Model(&models.ResourceSubmission{}).Where("share_id_hash=? AND status <> 'rejected'", hash).Count(&exists).Error; err != nil {
		return nil, err
	}
	if exists != 0 {
		return nil, ErrDuplicate
	}
	left, err := s.remaining(db, id, cfg.DailyLimit, time.Now())
	if err != nil {
		return nil, err
	}
	if left == 0 {
		return nil, ErrQuota
	}
	items, err := s.validateShare(ctx, id, share)
	if err != nil {
		return nil, err
	}
	if in.Title == "" {
		in.Title = "115 分享"
		if name := strings.TrimSpace(items[0].Name); name != "" && safeReviewText(name) && utf8.RuneCountInString(name) <= 200 {
			in.Title = name
		}
	}
	plain, err := json.Marshal(share)
	if err != nil {
		return nil, ErrInvalid
	}
	encrypted, err := s.box.Encrypt(string(plain))
	if err != nil {
		return nil, ErrUnavailable
	}
	row := models.ResourceSubmission{UserID: id, Source: "web", Status: "pending", ShareIDHash: hash, ShareCiphertext: encrypted, Title: in.Title, MediaType: in.MediaType, TmdbID: in.TmdbID, Note: in.Note, BasePoints: cfg.BasePoints, Items: items}
	if m.TelegramID > 0 {
		row.Source = "telegram"
	}
	if err := s.accept(ctx, m, &row); err != nil {
		return nil, err
	}
	return viewOf(&row), nil
}

// accept 以同一会员行锁串行化 Web 和 Bot 最后一个名额的竞争。
func (s *Service) accept(ctx context.Context, m Member, row *models.ResourceSubmission) error {
	cfg, err := s.settings(ctx)
	if err != nil {
		return ErrUnavailable
	}
	if err = checkTerms(cfg, row.BasePoints); err != nil {
		return err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := memberID(tx.Clauses(clause.Locking{Strength: "UPDATE"}), m); err != nil {
			return err
		}
		row.CreatedAt = time.Now()
		left, err := s.remaining(tx, row.UserID, cfg.DailyLimit, row.CreatedAt)
		if err != nil {
			return err
		}
		if left == 0 {
			return ErrQuota
		}
		return tx.Create(row).Error
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "uq_submission_active_share" {
		return ErrDuplicate
	}
	return err
}
