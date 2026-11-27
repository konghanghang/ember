package directplay

import "sync"

const targetGenerationCapacity = 4096

type targetGenerationKey struct {
	playbackAccountID string
	sha1              string
	size              int64
	targetParentID    string
}

// targetGenerationTracker 记录进程内每个目标文件的本地转存完成代际号，
// 用于在无锁竞争且无并发写入时安全跳过 resolveUnderLock 中的二次 targetSearch。
type targetGenerationTracker struct {
	mu           sync.Mutex
	next         uint64
	evictedFloor uint64
	entries      map[targetGenerationKey]uint64
}

// generation 返回当前目标键的代际号；未记录的键返回 evictedFloor，
// 保证即使发生容量淘汰也不会将曾变更过的键误判为未变化。
func (t *targetGenerationTracker) generation(key targetGenerationKey) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if value, ok := t.entries[key]; ok {
		return value
	}
	return t.evictedFloor
}

// bump 在一次目标转存确认可见后推进对应目标键的代际号。
func (t *targetGenerationTracker) bump(key targetGenerationKey) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.entries == nil {
		t.entries = make(map[targetGenerationKey]uint64)
	}
	t.next++
	if _, exists := t.entries[key]; !exists && len(t.entries) >= targetGenerationCapacity {
		var oldestKey targetGenerationKey
		var oldestGen uint64
		first := true
		for k, gen := range t.entries {
			if first || gen < oldestGen {
				oldestKey = k
				oldestGen = gen
				first = false
			}
		}
		delete(t.entries, oldestKey)
		if oldestGen > t.evictedFloor {
			t.evictedFloor = oldestGen
		}
	}
	t.entries[key] = t.next
	return t.next
}
