package payment

import "github.com/konghang/ember/backend/internal/models"

// PlanGroupView 承载套餐分组管理页的聚合展示字段，避免污染持久化模型。
type PlanGroupView struct {
	models.PlanGroup
	P115PlaybackAccountAlias     string `json:"p115PlaybackAccountAlias,omitempty"`
	PlanCount                    int64  `json:"planCount,omitempty"`
	UserCount                    int64  `json:"userCount,omitempty"`
	FollowingUserCount           int64  `json:"followingUserCount,omitempty"`
	MediaLibraryCount            int64  `json:"mediaLibraryCount,omitempty"`
	EmbyPolicyTemplateConfigured bool   `json:"embyPolicyTemplateConfigured"`
	PolicySyncStatus             string `json:"policySyncStatus,omitempty"`
}

func buildPlanGroupView(group models.PlanGroup) PlanGroupView {
	return PlanGroupView{PlanGroup: group}
}

func (v PlanGroupView) boundP115AccountID() string {
	if v.P115PlaybackAccountID == nil {
		return ""
	}
	return *v.P115PlaybackAccountID
}
