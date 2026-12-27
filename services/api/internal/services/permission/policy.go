package permission

import "slices"

// 运营权限按动作开放，新增管理接口默认由管理员独占。
var operatorActions = []string{
	"user.read", "user.toggle", "user.embyAccess", "user.syncRetry",
	"subscription.read", "subscription.approve", "subscription.dispatch", "subscription.ingest",
	"billing.plan.read", "billing.code.read", "billing.code.create", "billing.redemption.lookup", "billing.group.read",
	"submission.review", "mediaQuality.read",
	"mediaGap.read", "mediaGap.scanSeries", "mediaGap.dispatch", "mediaGap.review", "device.read", "device.logout",
	"p115Seat.read", "p115Seat.end",
	"telegram.keyword.manage", "telegram.verification.read", "telegram.ban.manage",
}

func List(role string, operator bool) []string {
	if role == "admin" || (role == "user" && operator) {
		return slices.Clone(operatorActions)
	}
	return []string{}
}
func Allows(role string, operator bool, action string) bool {
	return role == "admin" || (role == "user" && operator && slices.Contains(operatorActions, action))
}
