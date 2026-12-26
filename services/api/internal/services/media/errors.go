package media

import "errors"

var (
	ErrMediaQualityLibraryIDRequired = errors.New("libraryId 不能为空")
	ErrMediaQualityGroupIDRequired   = errors.New("groupId 不能为空")
	ErrMediaQualityUnavailable       = errors.New("暂无有效报告，请联系超级管理员扫描媒体库")
	ErrMediaQualityScanFailed        = errors.New("媒体库质量扫描失败")
	ErrMediaQualityScanInProgress    = errors.New("媒体库质量扫描进行中")
)
