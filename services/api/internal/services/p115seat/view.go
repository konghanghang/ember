package p115seat

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/permission"
	"gorm.io/gorm"
)

type Passenger struct {
	SeatID            string    `json:"seatId"`
	Username          string    `json:"username"`
	JoinedAt          time.Time `json:"joinedAt"`
	Serviceable       bool      `json:"serviceable"`
	UnavailableReason string    `json:"unavailableReason"`
	CanEnd            bool      `json:"canEnd"`
}
type HostView struct {
	HostEnabled          bool        `json:"hostEnabled"`
	BusinessTimezone     string      `json:"businessTimezone"`
	HostUserID           string      `json:"hostUserId,omitempty"`
	HostName             string      `json:"hostName,omitempty"`
	SharingVersion       string      `json:"sharingVersion,omitempty"`
	SharingEnabled       bool        `json:"sharingEnabled"`
	CanJoin              bool        `json:"canJoin"`
	CanEnable            bool        `json:"canEnable"`
	Serviceable          bool        `json:"serviceable"`
	UnavailableReason    string      `json:"unavailableReason"`
	MaxConcurrentStreams int         `json:"maxConcurrentStreams"`
	OwnerStreamLimit     int         `json:"ownerStreamLimit"`
	Capacity             int         `json:"capacity"`
	AvailableSeats       int         `json:"availableSeats"`
	PassengerCount       int         `json:"passengerCount"`
	OccupiedStreams      *int        `json:"occupiedStreams"`
	Passengers           []Passenger `json:"passengers"`
	Invites              []Invite    `json:"invites"`
}
type SeatView struct {
	BusinessTimezone  string     `json:"businessTimezone"`
	SeatID            string     `json:"seatId,omitempty"`
	SeatNumber        string     `json:"seatNumber,omitempty"`
	IsPassenger       bool       `json:"isPassenger"`
	HostName          string     `json:"hostName,omitempty"`
	JoinedAt          *time.Time `json:"joinedAt,omitempty"`
	PassengerCount    int        `json:"passengerCount"`
	Serviceable       bool       `json:"serviceable"`
	UnavailableReason string     `json:"unavailableReason"`
}

func masked(name string) string {
	chars := []rune(name)
	if len(chars) < 3 {
		return "***"
	}
	return string(chars[0]) + "***" + string(chars[len(chars)-1])
}

func (s *Service) Host(ctx context.Context, userID string) (HostView, error) {
	tx := db.DB.WithContext(ctx)
	rows, err := s.views(ctx, tx, []string{userID}, false)
	if err != nil {
		return HostView{}, err
	}
	v := rows[0]
	if !v.SharingEnabled {
		passenger, err := isPassenger(tx, userID)
		if err != nil {
			return HostView{}, err
		}
		v.CanEnable = v.CanEnable && !passenger
		v.CanJoin = v.CanJoin && !passenger
		return v, nil
	}
	err = openInvites(tx, userID).Select("id", "expires_at").Where("expires_at > ?", time.Now()).Order("expires_at DESC,id").Limit(24 * hourlyInviteLimit).Scan(&v.Invites).Error
	return v, err
}

func (s *Service) Seat(ctx context.Context, userID string) (SeatView, error) {
	tx := db.DB.WithContext(ctx)
	var seat models.P115Seat
	result := active(tx).Where("passenger_user_id = ?", userID).Limit(1).Find(&seat)
	if result.Error != nil || result.RowsAffected == 0 {
		return SeatView{BusinessTimezone: s.businessTimezone}, result.Error
	}
	hostID := *seat.HostUserID
	people, err := members(tx, []string{hostID, userID})
	if err != nil {
		return SeatView{}, err
	}
	var count int64
	if err := active(tx).Where("host_user_id = ?", hostID).Count(&count).Error; err != nil {
		return SeatView{}, err
	}
	accounts, err := accountsByHost(tx, []string{hostID})
	if err != nil {
		return SeatView{}, err
	}
	host := people[hostID]
	if host == nil {
		return SeatView{}, ErrNotFound
	}
	config, err := settings(tx, []string{hostID})
	if err != nil {
		return SeatView{}, err
	}
	reason := passengerReason(people[userID], hostReason(host, accounts[hostID], int(count), config[hostID].HostEnabled))
	// 尾号仅供脱敏重名时核对，实际操作仍使用完整 ID。
	v := SeatView{BusinessTimezone: s.businessTimezone, SeatID: seat.ID, SeatNumber: seat.ID[max(0, len(seat.ID)-6):], IsPassenger: true, HostName: masked(host.Username), JoinedAt: &seat.JoinedAt, PassengerCount: int(count), Serviceable: reason == "", UnavailableReason: reason}
	s.observe(ctx, v.Serviceable, seat)
	return v, nil
}

// 后台按车主分页，关键词允许查找车主或在车成员，空车与暂时解绑的车队也应可见。
func (s *Service) List(ctx context.Context, keyword string, page, pageSize int) ([]HostView, int64, error) {
	tx := db.DB.WithContext(ctx)
	q := tx.Model(&models.P115SeatHost{}).Where("sharing_enabled")
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		names := tx.Model(&models.User{}).Select("id").Where("strpos(lower(username),lower(?)) > 0", keyword)
		hosts := active(tx).Select("host_user_id").Where("passenger_user_id IN (?)", names)
		q = q.Where("(host_user_id IN (?) OR host_user_id IN (?))", names, hosts)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page = max(1, page)
	if pageSize < 1 {
		pageSize = 20
	}
	pageSize = min(100, pageSize)
	if int64(page-1) > total/int64(pageSize) {
		return []HostView{}, total, nil
	}
	var ids []string
	if err := q.Order("updated_at DESC, host_user_id").Limit(pageSize).Offset((page-1)*pageSize).Pluck("host_user_id", &ids).Error; err != nil {
		return nil, 0, err
	}
	rows, err := s.views(ctx, tx, ids, true)
	return rows, total, err
}

func members(tx *gorm.DB, ids []string) (map[string]*models.User, error) {
	var rows []models.User
	if err := tx.Select(memberColumns).Where("id IN ?", ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	users := make(map[string]*models.User, len(rows))
	for i := range rows {
		users[rows[i].ID] = &rows[i]
	}
	return users, nil
}

func accountsByHost(tx *gorm.DB, ids []string) (map[string]*models.P115Account, error) {
	var rows []models.P115Account
	err := tx.Select(accountColumns).Where("owner_user_id IN ? AND role = ? AND status <> ?", ids, models.P115AccountRolePlayback, models.P115AccountStatusRevoked).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	accounts := make(map[string]*models.P115Account, len(rows))
	for i := range rows {
		accounts[*rows[i].OwnerUserID] = &rows[i]
	}
	return accounts, nil
}

func hostReason(host *models.User, account *models.P115Account, count int, hostEnabled bool) string {
	switch {
	case !eligible(host):
		return "车主账号或套餐暂不可用"
	case !hostEnabled:
		return ErrHostDisabled.Error()
	case !p115account.SeatAccountReady(account, time.Now()):
		return "请检查个人 115 账号、目录、启用状态及清理容量"
	case *account.MaxConcurrentStreams < max(2, count+1):
		return fmt.Sprintf("当前车队至少需要 %d 路并发", max(2, count+1))
	default:
		return ""
	}
}

func passengerReason(u *models.User, reason string) string {
	if !eligible(u) {
		return "会员账号或套餐暂不可用"
	}
	if reason != "" {
		return "车队暂不可用"
	}
	return ""
}

type hostSettings struct {
	HostEnabled             bool
	ID                      string
	RiskAcknowledgedAt      *time.Time
	SharingEnabled          bool
	SimultaneousStreamLimit int
}

// 逐页批量解析车主的当前分组，无显式套餐时与播放选路一致读取默认分组。
func settings(tx *gorm.DB, ids []string) (map[string]hostSettings, error) {
	var rows []hostSettings
	err := tx.Table("users AS u").Select("u.id, h.sharing_enabled, h.risk_acknowledged_at, g.p115_seat_host_enabled AS host_enabled, t.simultaneous_stream_limit").
		Joins("LEFT JOIN p115_seat_hosts AS h ON h.host_user_id = u.id").
		Joins("LEFT JOIN plan_groups AS g ON g.key=COALESCE(u.plan_group, (SELECT key FROM plan_groups WHERE is_default ORDER BY key LIMIT 1))").
		Joins("LEFT JOIN plan_group_emby_policy_templates AS t ON t.plan_group_key=g.key").
		Where("u.id IN ?", ids).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	result := make(map[string]hostSettings, len(rows))
	for _, row := range rows {
		result[row.ID] = row
	}
	return result, nil
}

func (s *Service) views(ctx context.Context, tx *gorm.DB, ids []string, admin bool) ([]HostView, error) {
	out := make([]HostView, 0, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	// 车队重开时，旧成员列表不能携带新一轮的关闭凭据。用量与通知在只读事务结束后处理。
	groups := make(map[string][]models.P115Seat)
	involved := make(map[string]bool)
	actor, _ := permission.Operator(ctx)
	var users map[string]*models.User
	var accounts map[string]*models.P115Account
	var config map[string]hostSettings
	err := tx.Transaction(func(tx *gorm.DB) error {
		var seats []models.P115Seat
		if err := active(tx).Where("host_user_id IN ?", ids).Order("joined_at,id").Find(&seats).Error; err != nil {
			return err
		}
		allIDs := append([]string{}, ids...)
		for _, seat := range seats {
			hostID, passengerID := *seat.HostUserID, *seat.PassengerUserID
			groups[hostID] = append(groups[hostID], seat)
			allIDs = append(allIDs, passengerID)
			if actor == hostID || actor == passengerID {
				involved[hostID] = true
			}
		}
		var err error
		users, err = members(tx, allIDs)
		if err != nil {
			return err
		}
		accounts, err = accountsByHost(tx, ids)
		if err != nil {
			return err
		}
		config, err = settings(tx, ids)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, err
	}
	// 全页共用一次读超时，避免 Redis 异常时按车队数累加等待。
	usageCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	observations := make(map[bool][]models.P115Seat)
	for _, id := range ids {
		u := users[id]
		if u == nil {
			return nil, ErrNotFound
		}
		account := accounts[id]
		v := hostSummary(u, config[id], account, len(groups[id]))
		v.BusinessTimezone = s.businessTimezone
		if admin {
			v.HostUserID = id
			v.HostName = u.Username
			if actor != "" {
				v.HostName = masked(u.Username)
			}
		}
		v.OccupiedStreams = s.occupation(usageCtx, account)
		for _, seat := range groups[id] {
			member := users[*seat.PassengerUserID]
			if member == nil {
				return nil, ErrNotFound
			}
			reason := passengerReason(member, v.UnavailableReason)
			p := Passenger{SeatID: seat.ID, Username: member.Username, JoinedAt: seat.JoinedAt, Serviceable: reason == "", UnavailableReason: reason, CanEnd: true}
			if !admin || actor != "" {
				p.Username = masked(member.Username)
			}
			if admin && actor != "" {
				p.CanEnd = !involved[id] && permission.CanManageUser(actor, member)
			}
			if !admin {
				observations[p.Serviceable] = append(observations[p.Serviceable], seat)
			}
			v.Passengers = append(v.Passengers, p)
		}
		out = append(out, v)
	}
	for ready, batch := range observations {
		s.observe(ctx, ready, batch...)
	}
	return out, nil
}

func hostSummary(u *models.User, cfg hostSettings, a *models.P115Account, count int) HostView {
	reason := hostReason(u, a, count, cfg.HostEnabled)
	v := HostView{HostEnabled: cfg.HostEnabled, SharingEnabled: cfg.SharingEnabled, PassengerCount: count, UnavailableReason: reason, Serviceable: cfg.SharingEnabled && reason == "",
		CanEnable: !cfg.SharingEnabled && reason == "", CanJoin: !cfg.SharingEnabled && eligible(u), Passengers: []Passenger{}, Invites: []Invite{}}
	if cfg.SharingEnabled && cfg.RiskAcknowledgedAt != nil {
		v.SharingVersion = u.ID + ":" + cfg.RiskAcknowledgedAt.UTC().Format(time.RFC3339Nano)
	}
	if a != nil && a.MaxConcurrentStreams != nil {
		v.MaxConcurrentStreams = *a.MaxConcurrentStreams
		v.Capacity = max(0, v.MaxConcurrentStreams-1)
		v.OwnerStreamLimit = p115account.HostStreamLimit(v.MaxConcurrentStreams, count, cfg.SimultaneousStreamLimit)
		if v.Serviceable {
			v.AvailableSeats = max(0, v.Capacity-count)
		}
	}
	return v
}

func (s *Service) occupation(ctx context.Context, a *models.P115Account) *int {
	if ctx.Err() != nil || s.keys == nil || s.leases == nil || a == nil || a.ProviderUserID == nil {
		return nil
	}
	key, err := s.keys.PlaybackAccountKey(*a.ProviderUserID)
	if err != nil {
		return nil
	}
	usage, err := s.leases.AccountUsage(ctx, key, time.Now())
	if err != nil {
		logging.InfoCtx(ctx, "[P115Seat] 账号占用读取失败 accountId=%s errorType=%T", a.ID, err)
		return nil
	}
	return &usage.OccupiedStreams
}
