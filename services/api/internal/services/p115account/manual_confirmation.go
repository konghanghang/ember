package p115account

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

type ManualProof struct {
	Session      string
	Confirmation string
}

type AccountChange struct {
	Previous     string `json:"previous"`
	Next         string `json:"next"`
	Confirmation string `json:"confirmation"`
}

func (*AccountChange) Error() string { return "请确认更换 115 账号" }

// 手动绑定不依赖 Redis。短时确认只绑定登录会话、原记录版本与已核验的新身份，不能单独用于绑定。
func (s *Service) checkChange(c BindingCandidate, proof ManualProof, now time.Time) *AccountChange {
	if !c.Different {
		return nil
	}
	raw, _ := json.Marshal([]any{"manual-change", proof.Session, c.OwnerID, c.AccountID, c.ConfigVersion, c.ProviderUserID})
	prefix := fmt.Sprintf("change:%x:", sha256.Sum256(raw))
	if proof.Confirmation != "" {
		plain, err := s.cipher.Decrypt(proof.Confirmation)
		var until int64
		if err == nil {
			if n, e := fmt.Sscanf(plain, prefix+"%d", &until); n == 1 && e == nil && until > now.Unix() {
				return nil
			}
		}
	}
	sealed, _ := s.cipher.Encrypt(fmt.Sprintf("%s%d", prefix, now.Add(2*time.Minute).Unix()))
	return &AccountChange{Previous: c.Previous, Next: c.Next, Confirmation: sealed}
}

func (s *Service) manualBinding(ctx context.Context, ownerID, id string, in CreateAccountInput, proof ManualProof) (*models.P115Account, error) {
	c, err := s.PrepareBinding(ctx, ownerID, id, in)
	if err != nil {
		return nil, err
	}
	if change := s.checkChange(c, proof, time.Now()); change != nil {
		if change.Confirmation == "" {
			return nil, ErrStoreUnavailable
		}
		return nil, change
	}
	return s.CommitBinding(ctx, c)
}

func (s *Service) BindManualAdmin(ctx context.Context, id string, in CreateAccountInput, proof ManualProof) (*AccountSummary, error) {
	a, err := s.manualBinding(ctx, "", id, in, proof)
	if err != nil {
		return nil, err
	}
	return accountSummary(a), nil
}

func (s *Service) BindManualPersonal(ctx context.Context, ownerID string, update bool, cookie string, proof ManualProof) (*PersonalAccountSummary, error) {
	var id string
	if update {
		a, err := s.store.GetByOwner(ctx, ownerID)
		if err != nil {
			return nil, err
		}
		id = a.ID
	}
	a, err := s.manualBinding(ctx, ownerID, id, CreateAccountInput{Cookie: cookie}, proof)
	if err != nil {
		return nil, err
	}
	return personalAccountSummary(a), nil
}
