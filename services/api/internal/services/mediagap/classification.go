package mediagap

import (
	"fmt"
	"strconv"
	"time"

	"github.com/konghang/ember/backend/internal/models"
)

type seasonInventory struct {
	maxEpisode   int
	videos       int
	minutes      int
	owner        string
	airedCount   int
	airedThrough int
}

type inventorySnapshot struct {
	episodeInventory
	seasons   map[int]*seasonInventory
	positions map[int]string
	owners    map[string]string
}

func newInventory() *inventorySnapshot {
	return &inventorySnapshot{make(episodeInventory), make(map[int]*seasonInventory), make(map[int]string), make(map[string]string)}
}

// 合并同剧不同条目的集号，保留命中来源，跨集文件只算一个视频。
func (i *inventorySnapshot) add(item embyEpisodeItem, seriesID string) {
	s, e := item.ParentIndexNumber, item.IndexNumber
	if s <= 0 || e <= 0 || !hasPhysicalEpisodeMedia(item) {
		return
	}
	if i.seasons[s] == nil {
		i.seasons[s] = &seasonInventory{owner: seriesID}
		i.episodeInventory[s] = make(map[int]struct{})
	}
	season := i.seasons[s]
	season.videos++
	end := max(e, item.IndexNumberEnd)
	season.maxEpisode = max(season.maxEpisode, end)
	for n := e; n <= end; n++ {
		i.episodeInventory[s][n] = struct{}{}
		i.owners[buildEpisodeKey(s, n)] = seriesID
	}
	if end != e {
		return
	}
	if id, err := strconv.Atoi(extractProviderID(item.ProviderIDs, "Tmdb")); err == nil && id > 0 {
		i.positions[id] = fmt.Sprintf("S%02dE%02d", s, e)
	}
	if e == 1 && item.Path != "" && item.PartCount <= 1 && len(item.MediaSources) == 1 && item.RunTimeTicks > 0 {
		season.minutes = int(item.RunTimeTicks / 600000000)
	}
}

// 仅按同一单集的外部标识判断错位，避免按跨季集数猜测内容。
func (i *inventorySnapshot) classify(g *models.MediaGap) {
	season := i.seasons[g.Season]
	g.Category, g.CategoryReason = "", ""
	g.InventoryCount = len(i.episodeInventory[g.Season])
	g.MaxEpisode, g.RuntimeMinutes = 0, 0
	if season == nil {
		return
	}
	g.MaxEpisode = season.maxEpisode
	if season.videos == 1 {
		g.RuntimeMinutes = season.minutes
	}
	if season.airedCount > 0 {
		g.AiredThrough, g.AiredCount = season.airedThrough, season.airedCount
	}

	// 相同异常沿用人工判断，位置、时长或异常类型改变时重新复核。
	evidence := ""
	if pos := i.positions[g.EpisodeTmdbID]; pos != "" {
		evidence = fmt.Sprintf("numbering:%d:%s", g.EpisodeTmdbID, pos)
		g.Category = models.GapNumbering
		g.CategoryReason = "同一 TMDB 单集在 Emby 编为 " + pos
	} else if g.RuntimeMinutes >= 60 && g.AiredCount >= 20 {
		evidence = fmt.Sprintf("compilation:%d", g.RuntimeMinutes)
		g.Category = models.GapCompilation
		g.CategoryReason = fmt.Sprintf("本季仅收录 E01，时长 %d 分钟，已播 %d 集", g.RuntimeMinutes, g.AiredCount)
	}
	if evidence != g.ReviewEvidence {
		g.ReviewEvidence = evidence
		g.ReviewDecision = ""
	}
	if evidence != "" && g.ReviewDecision != "RESTORE" {
		return
	}
	g.CategoryReason = ""
	g.Category = models.GapTail
	if g.Episode < g.MaxEpisode {
		g.Category = models.GapMiddle
	}
}

// 已播数量按不同集号统计，不能用最大集号推算合集阈值。
func (inventory *inventorySnapshot) collectAired(missing map[string]scanCandidate, detail *tmdbSeasonResponse, seasonNumber int, seriesName string, today time.Time) int {
	examined := 0
	aired := map[int]bool{}
	facts := inventory.seasons[seasonNumber]
	for _, episodeMeta := range detail.Episodes {
		if episodeMeta.EpisodeNumber <= 0 {
			continue
		}
		airDate, ok := parseTMDBAirDate(episodeMeta.AirDate)
		if !ok || !airDate.Before(today) {
			continue
		}

		if aired[episodeMeta.EpisodeNumber] {
			continue
		}
		aired[episodeMeta.EpisodeNumber] = true
		facts.airedCount++
		facts.airedThrough = max(facts.airedThrough, episodeMeta.EpisodeNumber)
		examined++
		if inventory.has(seasonNumber, episodeMeta.EpisodeNumber) {
			continue
		}

		key := buildEpisodeKey(seasonNumber, episodeMeta.EpisodeNumber)
		missing[key] = scanCandidate{
			SeriesName:    seriesName,
			SeriesID:      facts.owner,
			EpisodeTmdbID: episodeMeta.ID,
			Season:        seasonNumber,
			Episode:       episodeMeta.EpisodeNumber,
			AirDate:       airDate,
		}
	}
	return examined
}
