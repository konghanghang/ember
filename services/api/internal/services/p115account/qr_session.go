package p115account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	p115 "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
	"github.com/konghang/ember/backend/internal/security/secretbox"
	"github.com/redis/go-redis/v9"
)

const qrLifetime = 2 * time.Minute

var (
	ErrQRUnavailable = errors.New("扫码服务暂不可用，请使用手动绑定")
	ErrQRBusy        = errors.New("操作过于频繁，请稍后再试")
	ErrQRExpired     = errors.New("二维码已失效，请刷新")
)

// QRLogin 只在服务端与 115 通信，登录凭证不经过 Web。
type QRLogin interface {
	Start(context.Context, string) (p115.QRChallenge, error)
	Poll(context.Context, p115.QRChallenge) (string, error)
	Finish(context.Context, p115.QRChallenge) (string, error)
}
type qrAccounts interface {
	BindingVersion(context.Context, string, string) (int64, error)
	PrepareBinding(context.Context, string, string, CreateAccountInput) (BindingCandidate, error)
	RevalidateBinding(context.Context, BindingCandidate) error
	CommitBinding(context.Context, BindingCandidate) (*models.P115Account, error)
}
type QRBinding struct {
	client   *redis.Client
	box      credentialCipher
	accounts qrAccounts
	login    QRLogin
}

func NewQRBinding(s *Service, redisURL, key string, login QRLogin) *QRBinding {
	q := &QRBinding{accounts: s, login: login}
	opts, err := redis.ParseURL(redisURL)
	if err != nil || login == nil {
		return q
	}
	box, err := secretbox.NewDerived(key, "p115-qr-session")
	if err != nil {
		return q
	}
	opts.MaxRetries = -1
	q.client = redis.NewClient(opts)
	q.box = box
	return q
}

func (q *QRBinding) Close() error {
	if q.client != nil {
		return q.client.Close()
	}
	return nil
}

type QRScope struct {
	UserID  string
	Admin   bool
	Session string
}

func (s QRScope) owner() string {
	if s.Admin {
		return ""
	}
	return s.UserID
}

// 每个会员只有一个个人绑定目标，跨登录会话更新时也要能废弃旧二维码。
func (s QRScope) key() string {
	if !s.Admin {
		return fmt.Sprintf("ember:p115:qr:owner:%x", sha256.Sum256([]byte(s.UserID)))
	}
	return fmt.Sprintf("ember:p115:qr:%x", sha256.Sum256([]byte(fmt.Sprintf("%t:%s:%s", s.Admin, s.UserID, s.Session))))
}

// InvalidatePersonal 只清理临时授权，Redis 故障不得阻断已提交的手动绑定或解绑。
func (q *QRBinding) InvalidatePersonal(ctx context.Context, userID string) {
	if q.client == nil || userID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := q.client.Del(ctx, QRScope{UserID: userID}.key()).Err(); err != nil {
		logging.InfoCtx(ctx, "[P115Account] 清理扫码会话失败 userId=%s errorType=%T", userID, err)
	}
}

type QRResult struct {
	Replay    bool      `json:"-"`
	SessionID string    `json:"sessionId"`
	Status    string    `json:"status"`
	ExpiresAt time.Time `json:"expiresAt"`
	PNG       []byte    `json:"png,omitempty"`
	Previous  string    `json:"previous,omitempty"`
	Next      string    `json:"next,omitempty"`
	AccountID string    `json:"accountId,omitempty"`
}

// Redis 只存密文。挑战、授权结果和管理端配置不能随状态查询响应下发。
type qrState struct {
	Login     string
	Scope     string
	Result    QRResult
	Challenge p115.QRChallenge
	Input     CreateAccountInput
	AccountID string
	Version   int64
	Candidate BindingCandidate
}

func (s *Service) BindingVersion(ctx context.Context, owner, id string) (int64, error) {
	if id == "" {
		if owner != "" {
			if _, err := s.store.GetByOwner(ctx, owner); err == nil {
				return 0, ErrPersonalAccountAlreadyExists
			} else if !errors.Is(err, ErrAccountNotFound) {
				return 0, err
			}
		}
		return 0, nil
	}
	a, err := s.store.GetByID(ctx, id)
	if err != nil {
		return 0, err
	}
	if !bindingOwner(a, owner) {
		return 0, ErrAccountNotFound
	}
	return a.ConfigVersion, nil
}

func (q *QRBinding) read(ctx context.Context, key string) (qrState, string, error) {
	var state qrState
	value, err := q.client.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return state, "", nil
	}
	if err != nil {
		return state, "", ErrQRUnavailable
	}
	plain, err := q.box.Decrypt(value)
	if err != nil || json.Unmarshal([]byte(plain), &state) != nil || state.Scope != key {
		return qrState{}, "", ErrQRUnavailable
	}
	return state, value, nil
}

// 以旧密文作为一次性版本，过期、取消和刷新都能阻断在途请求的迟到结果。
var replaceQR = redis.NewScript(`
local v = redis.call("GET", KEYS[1])
if not ((v or "") == ARGV[1]) then return 0 end
local ttl = tonumber(ARGV[3])
if ttl <= 0 then return 0 end
redis.call("SET", KEYS[1], ARGV[2], "PX", ttl)
return 1`)

func (q *QRBinding) save(ctx context.Context, key, old string, state qrState) (string, error) {
	state.Scope = key
	b, err := json.Marshal(state)
	if err != nil {
		return "", ErrQRUnavailable
	}
	sealed, err := q.box.Encrypt(string(b))
	if err != nil {
		return "", ErrQRUnavailable
	}
	ok, err := replaceQR.Run(ctx, q.client, []string{key}, old, sealed, time.Until(state.Result.ExpiresAt).Milliseconds()).Int()
	if err != nil {
		return "", ErrQRUnavailable
	}
	if ok != 1 {
		return "", ErrQRExpired
	}
	return sealed, nil
}

func (q *QRBinding) limit(ctx context.Context, key string, d time.Duration) error {
	ok, err := q.client.SetNX(ctx, key, "1", d).Result()
	if err != nil {
		return ErrQRUnavailable
	}
	if !ok {
		return ErrQRBusy
	}
	return nil
}

func (q *QRBinding) Start(ctx context.Context, scope QRScope, id, device string, in CreateAccountInput) (QRResult, error) {
	if q.client == nil || scope.Session == "" || scope.UserID == "" {
		return QRResult{}, ErrQRUnavailable
	}
	if in.Cookie != "" || (device != "web" && device != "android") || strings.TrimSpace(id) != id {
		return QRResult{}, p115.ErrInvalidRequest
	}
	version, err := q.accounts.BindingVersion(ctx, scope.owner(), id)
	if err != nil {
		return QRResult{}, err
	}
	key := scope.key()
	if err = q.limit(ctx, fmt.Sprintf("ember:p115:qr-start:%x", sha256.Sum256([]byte(scope.UserID))), 2*time.Second); err != nil {
		return QRResult{}, err
	}
	prev, raw, err := q.read(ctx, key)
	if err != nil {
		return QRResult{}, err
	}
	if prev.Result.Status == "committing" {
		return QRResult{}, ErrQRBusy
	}
	state := qrState{Login: scope.Session, Input: in, AccountID: id, Version: version, Result: QRResult{SessionID: rand.Text(), Status: "starting", ExpiresAt: time.Now().Add(qrLifetime)}}
	// 先作废旧会话，再获取新码，刷新失败也不能让旧挑战继续完成绑定。
	ticket, err := q.save(ctx, key, raw, state)
	if err != nil {
		return QRResult{}, err
	}
	challenge, err := q.login.Start(ctx, device)
	if err != nil {
		return QRResult{}, err
	}
	state.Result.Status = "waiting"
	state.Challenge = challenge
	if _, err = q.save(ctx, key, ticket, state); err != nil {
		return QRResult{}, err
	}
	state.Result.PNG = challenge.PNG
	return state.Result, nil
}

func (q *QRBinding) Step(ctx context.Context, scope QRScope, id, action string) (QRResult, error) {
	if q.client == nil || scope.Session == "" || scope.UserID == "" {
		return QRResult{}, ErrQRUnavailable
	}
	key := scope.key()
	state, raw, err := q.read(ctx, key)
	if err != nil {
		return QRResult{}, err
	}
	r := state.Result
	if state.Login != scope.Session || id == "" || id != r.SessionID || !r.ExpiresAt.After(time.Now()) {
		return QRResult{}, ErrQRExpired
	}
	switch r.Status {
	case "completed", "cancelled", "expired", "failed", "committing":
		r.Replay = true
		return r, nil
	}
	if action == "cancel" {
		result := QRResult{SessionID: id, Status: "cancelled", ExpiresAt: r.ExpiresAt}
		_, err = q.save(ctx, key, raw, qrState{Login: state.Login, Result: result})
		return result, err
	}
	if action == "confirm" {
		if r.Status != "confirm_change" {
			return QRResult{}, ErrQRExpired
		}
		if err = q.accounts.RevalidateBinding(ctx, state.Candidate); err != nil {
			return QRResult{}, err
		}
		return q.commit(ctx, key, raw, state)
	}
	if action != "poll" {
		return QRResult{}, p115.ErrInvalidRequest
	}
	if r.Status != "waiting" && r.Status != "scanned" {
		return r, nil
	}
	if err = q.limit(ctx, key+":poll", time.Second); err != nil {
		if errors.Is(err, ErrQRBusy) {
			return r, nil
		}
		return QRResult{}, err
	}
	status, err := q.login.Poll(ctx, state.Challenge)
	if err != nil {
		return QRResult{}, err
	}
	if status == "confirmed" {
		return q.collect(ctx, key, raw, state, scope.owner())
	}
	if status == "cancelled" || status == "expired" {
		state = qrState{Login: state.Login, Result: r}
	}
	state.Result.Status = status
	if status != r.Status {
		if _, err = q.save(ctx, key, raw, state); err != nil {
			return QRResult{}, err
		}
	}
	return state.Result, nil
}

func (q *QRBinding) collect(ctx context.Context, key, raw string, state qrState, owner string) (QRResult, error) {
	state.Result.Status = "verifying"
	ticket, err := q.save(ctx, key, raw, qrState{Login: state.Login, Result: state.Result})
	if err != nil {
		return QRResult{}, err
	}
	// 上游已确认后只领取一次，网络结果未知时要求重新发起。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	cookie, err := q.login.Finish(ctx, state.Challenge)
	if err == nil {
		in := state.Input
		in.Cookie = cookie
		in.AppType = state.Challenge.Device
		state.Candidate, err = q.accounts.PrepareBinding(ctx, owner, state.AccountID, in)
	}
	c := state.Candidate
	if err == nil && (c.OwnerID != owner || c.AccountID != state.AccountID || c.ConfigVersion != state.Version) {
		err = ErrCredentialChanged
	}
	if err != nil {
		state.Result.Status = "failed"
		_, _ = q.save(ctx, key, ticket, qrState{Login: state.Login, Result: state.Result})
		return QRResult{}, err
	}
	if !c.Different {
		return q.commit(ctx, key, ticket, state)
	}
	state.Result.Status = "confirm_change"
	state.Result.Previous, state.Result.Next = c.Previous, c.Next
	_, err = q.save(ctx, key, ticket, qrState{Login: state.Login, Result: state.Result, Candidate: c})
	return state.Result, err
}

func (q *QRBinding) commit(ctx context.Context, key, raw string, state qrState) (QRResult, error) {
	result := QRResult{SessionID: state.Result.SessionID, Status: "committing", ExpiresAt: state.Result.ExpiresAt}
	ticket, err := q.save(ctx, key, raw, qrState{Login: state.Login, Result: result})
	if err != nil {
		return QRResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	account, err := q.accounts.CommitBinding(ctx, state.Candidate)
	if err != nil {
		result.Status = "failed"
		_, _ = q.save(ctx, key, ticket, qrState{Login: state.Login, Result: result})
		return QRResult{}, err
	}
	result.AccountID, result.Status = account.ID, "completed"
	_, _ = q.save(ctx, key, ticket, qrState{Login: state.Login, Result: result})
	return result, nil
}
