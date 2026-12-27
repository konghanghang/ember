package mediagap

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/logging"
	"github.com/konghang/ember/backend/internal/models"
)

// 只有完整读取的空结果才能作为库存消失的依据。短页按实际返回数量继续。
func readItems[T embySeriesItem | embyEpisodeItem](ctx context.Context, client gapEmbyClient, q map[string]string) ([]T, error) {
	q["Recursive"] = "true"
	q["Limit"] = strconv.Itoa(scanPageSize)
	var items []T
	total := -1
	seen := map[string]bool{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		q["StartIndex"] = strconv.Itoa(len(items))
		body, err := client.GetWithAPIKey("/emby/Items", q)
		if err != nil {
			return nil, fmt.Errorf("读取 Emby 库存失败: %w", err)
		}
		var page struct {
			Items            []T
			TotalRecordCount *int
		}
		if json.Unmarshal(body, &page) != nil || page.Items == nil || page.TotalRecordCount == nil {
			return nil, fmt.Errorf("Emby 库存响应不完整")
		}
		if total < 0 {
			total = *page.TotalRecordCount
		}
		if total != *page.TotalRecordCount || len(items)+len(page.Items) > total || len(page.Items) == 0 && len(items) < total {
			return nil, fmt.Errorf("Emby 库存分页不完整")
		}
		for _, v := range page.Items {
			var id string
			switch item := any(v).(type) {
			case embySeriesItem:
				id = item.ID
			case embyEpisodeItem:
				id = item.ID
			}
			if id == "" || seen[id] {
				return nil, fmt.Errorf("Emby 库存条目标识缺失或重复")
			}
			seen[id] = true
		}
		items = append(items, page.Items...)
		if len(items) == total {
			return items, nil
		}
	}
}

// 常规扫描读取整库剧集，避免连载过滤漏掉同一剧的已完结版本。
func (s *Service) loadSeriesForScan(ctx context.Context, tmdbID string) ([]embySeriesItem, error) {
	q := map[string]string{"IncludeItemTypes": "Series", "Fields": "ProviderIds,Path,LocationType,Status,SeriesStatus"}
	if tmdbID != "" {
		q["AnyProviderIdEquals"] = "Tmdb." + tmdbID
	}
	all, err := readItems[embySeriesItem](ctx, s.embyService, q)
	if err != nil {
		return nil, err
	}
	items := all[:0]
	for _, item := range all {
		if tmdbID != "" && extractProviderID(item.ProviderIDs, "Tmdb") != tmdbID {
			return nil, fmt.Errorf("Emby 剧集标识不匹配")
		}
		if isScannableSeries(item, false) {
			items = append(items, item)
		}
	}
	return items, nil
}

// 常规扫描只对连载列表以外的开放工单补查库存，不为已完结剧生成新工单。
func (s *Service) scanLibrary(ctx context.Context, req ScanRequest, at, today time.Time) (*ScanResult, error) {
	target := strings.TrimSpace(req.TMDBID)
	items, err := s.loadSeriesForScan(ctx, target)
	if err != nil {
		return nil, err
	}
	groups := map[string][]embySeriesItem{}
	discover := map[string]bool{}
	var jobs []embySeriesItem
	for _, item := range items {
		id := extractProviderID(item.ProviderIDs, "Tmdb")
		if !discover[id] && !req.StockOnly && (target != "" || isScannableSeries(item, true)) {
			discover[id] = true
			jobs = append(jobs, item)
		}
		groups[id] = append(groups[id], item)
	}
	var ids []string
	if target == "" {
		if err := db.DB.WithContext(ctx).Model(&models.MediaGap{}).Where("status IN ?", openGapStatuses).Distinct("tmdb_id").Pluck("tmdb_id", &ids).Error; err != nil {
			return nil, fmt.Errorf("查询待复核剧集失败: %w", err)
		}
	} else if !discover[target] {
		ids = []string{target}
	}
	for _, id := range ids {
		if !discover[id] && strings.TrimSpace(id) != "" {
			job := embySeriesItem{ProviderIDs: map[string]string{"Tmdb": id}}
			if group := groups[id]; len(group) > 0 {
				job = group[0]
			}
			jobs = append(jobs, job)
		}
	}
	result := scanSeriesBatch(ctx, jobs, func(job embySeriesItem) (*scanSeriesStats, error) {
		id := extractProviderID(job.ProviderIDs, "Tmdb")
		series := groups[id]
		stock := !discover[id]
		if len(series) == 0 && target == "" {
			found, err := s.loadSeriesForScan(ctx, id)
			if err != nil {
				return nil, err
			}
			series = found
		}
		if len(series) == 0 {
			result := db.DB.WithContext(ctx).Model(&models.MediaGap{}).Where("tmdb_id = ? AND status IN ?", id, openGapStatuses).Updates(map[string]any{"category": models.GapReview, "category_reason": "Emby 中未找到该剧", "last_scanned_at": at})
			logging.InfoCtx(ctx, "[MediaGap] 未找到剧集 tmdbId=%s review=%d", id, result.RowsAffected)
			return &scanSeriesStats{Updated: int(result.RowsAffected)}, result.Error
		}
		return s.scanSingleSeries(ctx, series, at, today, req.Force, stock)
	})
	for j := range result.Failures {
		result.Failures[j].StockOnly = !discover[result.Failures[j].TmdbID]
	}
	result.ScannedAt = at
	result.SeriesNotFound = target != "" && len(items) == 0 && result.SkippedSeries == 0
	return result, nil
}

// 任一条目库存不完整时整剧失败，避免用局部库存核销或清理。
func (s *Service) fetchEpisodeInventory(ctx context.Context, series []embySeriesItem) (*inventorySnapshot, error) {
	inv := newInventory()
	allowed := make(map[string]bool, len(series))
	for _, v := range series {
		allowed[v.ID] = true
	}
	// 同组多个父级可能返回同一分集。按首次出现顺序入库，允许后续响应补足归属。
	type entry struct {
		item   embyEpisodeItem
		parent string
	}
	var unique []entry
	seen := make(map[string]int)
	for _, v := range series {
		items, err := readItems[embyEpisodeItem](ctx, s.embyService, map[string]string{
			"ParentId": v.ID, "IncludeItemTypes": "Episode",
			"Fields": "SeriesId,ParentIndexNumber,IndexNumber,IndexNumberEnd,LocationType,Path,MediaSources,IsMissing,ProviderIds,RunTimeTicks,PartCount",
		})
		if err != nil {
			logging.InfoCtx(ctx, "[MediaGap] 分集库存读取失败 tmdbId=%s seriesId=%s", extractProviderID(v.ProviderIDs, "Tmdb"), v.ID)
			return nil, err
		}
		for _, item := range items {
			if item.SeriesID != "" && !allowed[item.SeriesID] {
				logging.InfoCtx(ctx, "[MediaGap] 分集归属超出剧集组 parentId=%s seriesId=%s itemId=%s", v.ID, item.SeriesID, item.ID)
				return nil, fmt.Errorf("Emby 分集归属不匹配")
			}
			if len(series) == 1 {
				inv.add(item, v.ID)
				continue
			}
			idx, duplicate := seen[item.ID]
			if !duplicate {
				seen[item.ID] = len(unique)
				unique = append(unique, entry{item, v.ID})
				continue
			}
			first := &unique[idx].item
			if !sameEpisodeEvidence(*first, item) {
				logging.InfoCtx(ctx, "[MediaGap] 跨版本分集证据冲突 parentId=%s itemId=%s", v.ID, item.ID)
				return nil, fmt.Errorf("Emby 分集库存证据冲突")
			}
			if first.SeriesID == "" {
				first.SeriesID = item.SeriesID
			}
		}
	}
	for _, e := range unique {
		owner := e.item.SeriesID
		if owner == "" {
			owner = e.parent
		}
		inv.add(e.item, owner)
	}
	return inv, nil
}

// 重复条目的核销范围或分类依据发生变化时，不能用某一次响应代表整剧库存。
func sameEpisodeEvidence(a, b embyEpisodeItem) bool {
	return (a.SeriesID == "" || b.SeriesID == "" || a.SeriesID == b.SeriesID) &&
		a.ParentIndexNumber == b.ParentIndexNumber && a.IndexNumber == b.IndexNumber &&
		max(a.IndexNumber, a.IndexNumberEnd) == max(b.IndexNumber, b.IndexNumberEnd) &&
		hasPhysicalEpisodeMedia(a) == hasPhysicalEpisodeMedia(b) &&
		extractProviderID(a.ProviderIDs, "Tmdb") == extractProviderID(b.ProviderIDs, "Tmdb") &&
		a.RunTimeTicks == b.RunTimeTicks && a.PartCount == b.PartCount &&
		(a.Path == "") == (b.Path == "") && len(a.MediaSources) == len(b.MediaSources)
}
