package mediagap

import (
	"encoding/json"
	"fmt"
)

// 运营只能选择当前搜索快照中的候选，避免暴露站点凭证或接受客户端自定义下发内容。
func (s SearchSnapshot) operatorCandidateID(index int) string {
	return fmt.Sprintf("%d-%d", s.SearchedAt.UnixNano(), index)
}

func operatorCandidate(snapshot, id string) (SearchCandidate, error) {
	var s SearchSnapshot
	if err := json.Unmarshal([]byte(snapshot), &s); err != nil {
		return SearchCandidate{}, ErrMediaGapCandidate
	}
	for i, c := range s.Candidates {
		if s.operatorCandidateID(i) == id {
			return c, nil
		}
	}
	return SearchCandidate{}, ErrMediaGapCandidate
}

// RedactOperatorSnapshots 同时清除搜索和历史下发中携带的上游数据。
func (dto *MediaGapDTO) RedactOperatorSnapshots() {
	dto.DispatchSnapshot = nil
	dto.LastDispatchError = nil
	if s := dto.SearchSnapshot; s != nil {
		for i := range s.Candidates {
			s.Candidates[i].ID = s.operatorCandidateID(i)
			s.Candidates[i].Payload = nil
		}
	}
}
