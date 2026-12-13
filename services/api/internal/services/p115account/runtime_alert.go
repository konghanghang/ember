package p115account

import (
	"context"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

// AccountAlertEvent 描述一次运行期状态变化，只含告警所需的非敏感信息。
type AccountAlertEvent struct {
	AccountID   string
	Alias       string
	Role        models.P115AccountRole
	OwnerUserID string
	Status      models.P115AccountStatus
	ReasonCode  string
	OccurredAt  time.Time
}

// AccountAlertSink 接收账号进入问题状态的事件；实现方必须立即返回，不得阻塞播放请求。
type AccountAlertSink interface {
	AccountStatusChanged(context.Context, AccountAlertEvent)
}

var alertingStatuses = map[models.P115AccountStatus]bool{
	models.P115AccountStatusExpired:     true,
	models.P115AccountStatusError:       true,
	models.P115AccountStatusCoolingDown: true,
}

// SetAlertSink 设置状态变化告警接收方；nil 表示不告警。
func (s *Service) SetAlertSink(sink AccountAlertSink) {
	s.alertSink = sink
}

// emitStatusAlert 仅在本次回写成功且状态从其他状态进入问题状态时发出一次告警。
func (s *Service) emitStatusAlert(ctx context.Context, account ActiveAccountCredential, mutation runtimeHealthMutation) {
	ref := account.runtimeRef
	if s.alertSink == nil || !alertingStatuses[mutation.Status] || ref.previousStatus == mutation.Status {
		return
	}
	s.alertSink.AccountStatusChanged(ctx, AccountAlertEvent{
		AccountID:   ref.accountID,
		Alias:       ref.alias,
		Role:        account.Role,
		OwnerUserID: ref.ownerUserID,
		Status:      mutation.Status,
		ReasonCode:  mutation.Code,
		OccurredAt:  mutation.At,
	})
}
