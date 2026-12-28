package playbackgateway

import (
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/konghang/ember/backend/internal/services/embytoken"
)

const (
	defaultPlaybackProofTTL        = 5 * time.Minute
	stoppedRevalidationTTL         = 5 * time.Second
	suppressStopped                = "stopped_window"
	suppressRejected               = "client_playback_rejected"
	playbackTransferIntentTTL      = 30 * time.Second
	defaultPlaybackProofMaxEntries = 4096
	maxPlaybackEntriesPerMapping   = 64
	maxProofMappingIDBytes         = 25
	maxProofServerIDBytes          = 64
	maxProofUserIDBytes            = 25
	maxProofEmbyUserIDBytes        = 50
	maxProofDeviceIDBytes          = 256
	maxProofClientNameBytes        = 128
	maxProofItemIDBytes            = 128
	maxProofMediaSourceIDBytes     = 128
	maxProofPlaySessionIDBytes     = 128
	maxProofPathBytes              = 8192
	maxProofContainerBytes         = 64
)

// PlaybackProof is one short-lived, in-process authorization observation from
// a successful Emby PlaybackInfo response. It never contains the raw Token.
type PlaybackProof struct {
	MappingID            string
	ServerID             string
	UserID               string
	EmbyUserID           string
	DeviceID             string
	ClientName           string
	ItemID               string
	MediaSourceID        string
	PlaySessionID        string
	Path                 string
	Size                 int64
	Container            string
	IsRemote             bool
	SupportsDirectPlay   bool
	SupportsDirectStream bool
	SupportsTranscoding  bool
	AuthorizedAt         time.Time
	ExpiresAt            time.Time
	transferIntent       bool
	transferIntentUntil  time.Time
	intentOriginSession  string
	generation           uint64
}

// playbackIntentGrant binds a retained client intent to at most one internal session.
type playbackIntentGrant struct {
	source         PlaybackProof
	boundSessionID string
}

type playbackProofKey struct {
	mappingID     string
	itemID        string
	mediaSourceID string
	playSessionID string
}

// playbackProofPublishGuard belongs to one internal request or client response
// observation. It prevents late completion replacing a newer item snapshot and
// lives only until its owner returns; client observations supersede internals.
type playbackProofPublishGuard struct {
	mappingID    string
	itemID       string
	deviceID     string
	client       bool
	invalidated  bool
	revalidation *playbackRevalidationSnapshot
}

type playbackProofLookupStatus uint8

const (
	playbackProofMissing playbackProofLookupStatus = iota
	playbackProofFound
	playbackProofExpired
)

type playbackProofCache struct {
	mu            sync.Mutex
	entries       map[playbackProofKey]PlaybackProof
	intents       map[playbackProofKey]playbackIntentGrant
	sessions      map[playbackProofKey]playbackSessionBinding
	suppressions  map[playbackProofKey]playbackRevalidationSuppression
	maxEntries    int
	ttl           time.Duration
	now           func() time.Time
	generation    uint64
	publications  map[*playbackProofPublishGuard]struct{}
	revalidations map[string]*playbackRevalidationCall
	lifecycle     map[playbackProofKey]playbackProofLifecycle
}

// playbackRevalidationSuppression blocks cold-session PlaybackInfo revalidation
// after an explicit client PlaybackInfo rejection or Stopped event.
type playbackRevalidationSuppression struct {
	reason   string
	created  time.Time
	until    time.Time
	sequence uint64
}

// playbackProofLifecycle keeps delivery/stop observations separate from the
// immutable authorized media snapshot; each record belongs to one generation.
type playbackProofLifecycle struct {
	generation uint64
	admitted   bool
	stopped    bool
}

// newPlaybackProofCache creates a bounded cache with no background goroutine;
// expiration and capacity cleanup happen lazily during cache operations.
func newPlaybackProofCache(maxEntries int, ttl time.Duration) *playbackProofCache {
	return &playbackProofCache{
		entries: make(map[playbackProofKey]PlaybackProof), maxEntries: maxEntries,
		intents:      make(map[playbackProofKey]playbackIntentGrant),
		sessions:     make(map[playbackProofKey]playbackSessionBinding),
		suppressions: make(map[playbackProofKey]playbackRevalidationSuppression),
		publications: make(map[*playbackProofPublishGuard]struct{}),
		lifecycle:    make(map[playbackProofKey]playbackProofLifecycle),
		ttl:          ttl, now: time.Now,
	}
}

// Record validates and stores proofs with one shared authorization timestamp.
// Each write invalidates pending publishers for the same item. It returns the
// number of valid entries written.
func (cache *playbackProofCache) Record(proofs []PlaybackProof) int {
	if cache == nil || cache.maxEntries <= 0 || cache.ttl <= 0 || cache.now == nil {
		return 0
	}
	now := cache.now().UTC()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	for _, proof := range proofs {
		if validPlaybackProof(proof) {
			cache.invalidatePublicationsLocked(proof.MappingID, proof.ItemID, true)
		}
	}
	return cache.recordLocked(proofs, now)
}

// recordLocked writes validated proofs with one timestamp and new generations;
// callers own the cache lock and the decision to supersede an item snapshot.
func (cache *playbackProofCache) recordLocked(proofs []PlaybackProof, now time.Time) int {
	cache.pruneExpiredLocked(now)
	written := 0
	for _, proof := range proofs {
		if !validPlaybackProof(proof) {
			continue
		}
		key := playbackProofKey{
			mappingID: proof.MappingID, itemID: proof.ItemID,
			mediaSourceID: proof.MediaSourceID, playSessionID: proof.PlaySessionID,
		}
		makePlaybackCacheRoomLocked(cache.entries, key, cache.maxEntries, func(proof PlaybackProof) (time.Time, uint64) { return proof.AuthorizedAt, proof.generation })
		proof.AuthorizedAt = now
		proof.ExpiresAt = now.Add(cache.ttl)
		cache.generation++
		proof.generation = cache.generation
		if proof.transferIntent {
			if proof.transferIntentUntil.IsZero() {
				proof.transferIntentUntil = now.Add(playbackTransferIntentTTL)
			}
			if proof.ExpiresAt.Before(proof.transferIntentUntil) {
				proof.transferIntentUntil = proof.ExpiresAt
			}
		} else {
			proof.transferIntentUntil = time.Time{}
		}
		cache.entries[key] = proof
		state := playbackProofLifecycle{generation: proof.generation}
		origin := proof.intentOriginSession
		if origin == "" {
			origin = proof.PlaySessionID
		}
		for bindingKey, binding := range cache.sessions {
			if binding.leaseBacked && bindingKey.playSessionID == origin && matchingIntentMedia(binding.source, proof) {
				state.admitted = true
				break
			}
		}
		cache.lifecycle[key] = state
		written++
	}
	cache.pruneExpiredLocked(now)
	return written
}

// BeginOnDemand atomically rechecks current proof reuse before registering a
// bounded request-lifetime publication guard. A zero proof and nil guard mean
// capacity is exhausted; invalidated guards retain their slot until released.
func (cache *playbackProofCache) BeginOnDemand(principal embytoken.Principal, itemID, mediaSourceID string) (PlaybackProof, *playbackProofPublishGuard) {
	if cache == nil || cache.now == nil || cache.maxEntries <= 0 || cache.ttl <= 0 {
		return PlaybackProof{}, nil
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.pruneExpiredLocked(cache.now().UTC())
	if proof, ok := cache.lookupLatestMediaSourceLocked(principal, itemID, mediaSourceID); ok {
		return proof, nil
	}
	if len(cache.publications) >= cache.maxEntries {
		return PlaybackProof{}, nil
	}
	guard := &playbackProofPublishGuard{mappingID: principal.MappingID, itemID: itemID, deviceID: principal.DeviceID}
	cache.publications[guard] = struct{}{}
	return PlaybackProof{}, guard
}

// BeginClient atomically clears the prior snapshot and supersedes older
// observations before reading a client response body. Capacity rejection still
// fails closed, but never permits an unguarded completion to write later.
func (cache *playbackProofCache) BeginClient(mappingID, itemID string) *playbackProofPublishGuard {
	if cache == nil {
		return nil
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.invalidateItemLocked(mappingID, itemID, true)
	if cache.now == nil || cache.maxEntries <= 0 || cache.ttl <= 0 || len(cache.publications) >= cache.maxEntries {
		return nil
	}
	guard := &playbackProofPublishGuard{mappingID: mappingID, itemID: itemID, client: true}
	cache.publications[guard] = struct{}{}
	return guard
}

// ReleasePublication releases an internal or client guard on every completion,
// cancellation, error or panic path without affecting any cached media proof.
func (cache *playbackProofCache) ReleasePublication(guard *playbackProofPublishGuard) {
	if cache == nil || guard == nil {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	delete(cache.publications, guard)
}

// PublishOnDemand replaces one device's complete item snapshot only while its
// request guard remains current. It invalidates competing internal requests,
// including other sources on the same device, so late responses cannot reverse
// that device's newer state or supersede a different device's pending response.
func (cache *playbackProofCache) PublishOnDemand(guard *playbackProofPublishGuard, proofs []PlaybackProof) (int, bool) {
	return cache.publishGuarded(guard, proofs, false)
}

// PublishClient conditionally replaces the complete item snapshot, including
// an empty failed response. Superseded client bodies cannot undo newer intent.
func (cache *playbackProofCache) PublishClient(guard *playbackProofPublishGuard, proofs []PlaybackProof) (int, bool) {
	return cache.publishGuarded(guard, proofs, true)
}

// publishClientEvidence publishes intent, media proofs and rejected-source
// suppressions under the same generation guard. A slow or superseded response
// cannot resurrect either observation.
func (cache *playbackProofCache) publishClientEvidence(guard *playbackProofPublishGuard, proofs, intents []PlaybackProof, rejectedKeys []playbackProofKey) (int, int, bool) {
	return cache.publishEvidence(guard, proofs, intents, rejectedKeys, true)
}

// publishGuarded applies one current result under the cache lock. Internal
// results cannot supersede client bodies still being inspected; their final
// successful or empty client snapshot remains authoritative over those GETs.
func (cache *playbackProofCache) publishGuarded(guard *playbackProofPublishGuard, proofs []PlaybackProof, client bool) (int, bool) {
	written, _, published := cache.publishEvidence(guard, proofs, nil, nil, client)
	return written, published
}

// publishEvidence retains bounded client grants separately and only lends them
// to an independently validated internal media proof of the same identity/path.
func (cache *playbackProofCache) publishEvidence(guard *playbackProofPublishGuard, proofs, intents []PlaybackProof, rejectedKeys []playbackProofKey, client bool) (int, int, bool) {
	if cache == nil || guard == nil {
		return 0, 0, false
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if _, active := cache.publications[guard]; !active || guard.invalidated || guard.client != client {
		return 0, 0, false
	}
	if client {
		cache.invalidateItemLocked(guard.mappingID, guard.itemID, true)
	} else {
		cache.invalidateOnDemandItemLocked(guard.mappingID, guard.itemID, guard.deviceID)
	}
	now := cache.now().UTC()
	cache.pruneExpiredLocked(now)
	if client && len(rejectedKeys) > 0 {
		cache.recordRevalidationSuppressionsLocked(rejectedKeys, now, cache.ttl, suppressRejected)
	}
	retained := 0
	for _, intent := range intents {
		key := playbackProofKey{intent.MappingID, intent.ItemID, intent.MediaSourceID, intent.PlaySessionID}
		makePlaybackCacheRoomLocked(cache.intents, key, cache.maxEntries, func(grant playbackIntentGrant) (time.Time, uint64) {
			return grant.source.AuthorizedAt, grant.source.generation
		})
		intent.AuthorizedAt = now
		intent.transferIntentUntil = now.Add(playbackTransferIntentTTL)
		cache.generation++
		intent.generation = cache.generation
		cache.intents[key] = playbackIntentGrant{source: intent}
		retained++
	}
	if !client {
		proofs = append([]PlaybackProof(nil), proofs...)
		for i := range proofs {
			proofs[i] = cache.inheritIntentLocked(proofs[i], now)
		}
	}
	return cache.recordLocked(proofs, now), retained, true
}

// inheritIntentLocked binds one independently valid internal proof to the
// remaining lifetime of a matching client grant. The caller holds cache.mu.
func (cache *playbackProofCache) inheritIntentLocked(proof PlaybackProof, now time.Time) PlaybackProof {
	proof.transferIntent = false
	proof.transferIntentUntil = time.Time{}
	proof.intentOriginSession = ""
	if !validPlaybackProof(proof) {
		return proof
	}
	proof.intentOriginSession = cache.sessionOriginLocked(proof, now)
	for key, grant := range cache.intents {
		intent := grant.source
		if !matchingIntentMedia(intent, proof) || now.Before(intent.AuthorizedAt) || !intent.transferIntentUntil.After(now) ||
			(grant.boundSessionID != "" && grant.boundSessionID != proof.PlaySessionID) {
			continue
		}
		proof.transferIntent = true
		proof.transferIntentUntil = intent.transferIntentUntil
		proof.intentOriginSession = intent.PlaySessionID
		// Each grant may bind to only one supplemented session.
		grant.boundSessionID = proof.PlaySessionID
		cache.intents[key] = grant
		break
	}
	return proof
}

// matchingIntentMedia requires the complete principal and source location;
// differing sessions are allowed only at guarded internal publication.
func matchingIntentMedia(intent, proof PlaybackProof) bool {
	return intent.MappingID == proof.MappingID && intent.ServerID == proof.ServerID &&
		intent.UserID == proof.UserID && intent.EmbyUserID == proof.EmbyUserID &&
		intent.DeviceID == proof.DeviceID && intent.ClientName == proof.ClientName &&
		intent.ItemID == proof.ItemID && intent.MediaSourceID == proof.MediaSourceID &&
		intent.Path == proof.Path && intent.Container == proof.Container && !proof.IsRemote &&
		(intent.Size <= 0 || proof.Size == intent.Size)
}

// invalidatePublicationsLocked revokes only in-flight results for one item;
// no tombstone survives after the owning requests release their guards.
func (cache *playbackProofCache) invalidatePublicationsLocked(mappingID, itemID string, includeClients bool) {
	for guard := range cache.publications {
		if guard.mappingID == mappingID && guard.itemID == itemID && (includeClients || !guard.client) {
			guard.invalidated = true
		}
	}
}

// CanCreateTransfer rechecks the exact proof under the cache lock at the
// transfer admission point. Reads never extend intent and replaced proofs
// cannot lend a newer intent to an already queued video request.
func (cache *playbackProofCache) CanCreateTransfer(snapshot PlaybackProof, principal embytoken.Principal) bool {
	if cache == nil || cache.now == nil || snapshot.generation == 0 || !playbackProofMatchesPrincipal(snapshot, principal) {
		return false
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	now := cache.now()
	current, ok := cache.entries[playbackProofKey{
		mappingID: snapshot.MappingID, itemID: snapshot.ItemID,
		mediaSourceID: snapshot.MediaSourceID, playSessionID: snapshot.PlaySessionID,
	}]
	return ok && current.generation == snapshot.generation && current.Path == snapshot.Path &&
		playbackProofMatchesPrincipal(current, principal) && !now.Before(current.AuthorizedAt) && current.ExpiresAt.After(now) &&
		current.transferIntentUntil.After(now)
}

// RevokeTransferIntent clears only matching session intent after a successful
// Stopped forward. An omitted source covers all sources of that item/session;
// the reusable media proofs and other sessions remain available. This revokes
// recorded grants, not a still-in-flight explicit PlaybackInfo response.
func (cache *playbackProofCache) RevokeTransferIntent(principal embytoken.Principal, itemID, mediaSourceID, playSessionID string) int {
	if cache == nil {
		return 0
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	revoked := 0
	for key, grant := range cache.intents {
		intent := grant.source
		if key.itemID == itemID && (key.playSessionID == playSessionID || grant.boundSessionID == playSessionID) &&
			(mediaSourceID == "" || key.mediaSourceID == mediaSourceID) && playbackProofMatchesPrincipal(intent, principal) {
			delete(cache.intents, key)
			revoked++
		}
	}
	for key, proof := range cache.entries {
		if key.itemID != itemID || (key.playSessionID != playSessionID && proof.intentOriginSession != playSessionID) ||
			(mediaSourceID != "" && key.mediaSourceID != mediaSourceID) ||
			!playbackProofMatchesPrincipal(proof, principal) || proof.transferIntentUntil.IsZero() {
			continue
		}
		proof.transferIntent = false
		proof.transferIntentUntil = time.Time{}
		cache.entries[key] = proof
		revoked++
	}
	return revoked
}

// Lookup requires the exact composite key and lazily removes an expired entry.
func (cache *playbackProofCache) Lookup(mappingID, itemID, mediaSourceID, playSessionID string) (PlaybackProof, bool) {
	proof, status := cache.lookup(mappingID, itemID, mediaSourceID, playSessionID)
	return proof, status == playbackProofFound
}

// LookupLatestMediaSource returns the freshest non-expired proof matching the
// complete principal and item/source when a later stream omits PlaySessionId.
func (cache *playbackProofCache) LookupLatestMediaSource(principal embytoken.Principal, itemID, mediaSourceID string) (PlaybackProof, bool) {
	if cache == nil || cache.now == nil {
		return PlaybackProof{}, false
	}
	now := cache.now().UTC()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.pruneExpiredLocked(now)
	return cache.lookupLatestMediaSourceLocked(principal, itemID, mediaSourceID)
}

// lookupLatestMediaSourceLocked filters identity before choosing the latest
// proof, so another device's newer observation cannot hide a reusable proof.
// The caller can atomically combine reuse with owner guard registration.
func (cache *playbackProofCache) lookupLatestMediaSourceLocked(principal embytoken.Principal, itemID, mediaSourceID string) (PlaybackProof, bool) {
	var latest PlaybackProof
	found := false
	for key, proof := range cache.entries {
		if key.mappingID != principal.MappingID || key.itemID != itemID || key.mediaSourceID != mediaSourceID || !playbackProofMatchesPrincipal(proof, principal) {
			continue
		}
		if !found || proof.AuthorizedAt.After(latest.AuthorizedAt) ||
			proof.AuthorizedAt.Equal(latest.AuthorizedAt) && proof.generation > latest.generation {
			latest = proof
			found = true
		}
	}
	return latest, found
}

// lookup distinguishes an exact expired proof from one that never existed so
// the final decision log can explain fallback without exposing cached content.
func (cache *playbackProofCache) lookup(mappingID, itemID, mediaSourceID, playSessionID string) (PlaybackProof, playbackProofLookupStatus) {
	if cache == nil || cache.now == nil {
		return PlaybackProof{}, playbackProofMissing
	}
	key := playbackProofKey{mappingID: mappingID, itemID: itemID, mediaSourceID: mediaSourceID, playSessionID: playSessionID}
	now := cache.now().UTC()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	proof, ok := cache.entries[key]
	if !ok {
		return PlaybackProof{}, playbackProofMissing
	}
	if !proof.ExpiresAt.After(now) {
		delete(cache.entries, key)
		return PlaybackProof{}, playbackProofExpired
	}
	return proof, playbackProofFound
}

// InvalidateItem removes every proof for one mapping/item before a newer
// eligible PlaybackInfo response is evaluated, preventing stale success reuse.
func (cache *playbackProofCache) InvalidateItem(mappingID, itemID string) {
	if cache == nil {
		return
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.invalidateItemLocked(mappingID, itemID, true)
}

// invalidateItemLocked clears an item snapshot and invalidates its pending
// internal publishers. Client observations are invalidated only when a newer
// client observation or explicit invalidation supersedes their authority.
func (cache *playbackProofCache) invalidateItemLocked(mappingID, itemID string, includeClients bool) {
	cache.invalidatePublicationsLocked(mappingID, itemID, includeClients)
	if includeClients {
		for key := range cache.sessions {
			if key.mappingID == mappingID && key.itemID == itemID {
				delete(cache.sessions, key)
			}
		}
		for key := range cache.intents {
			if key.mappingID == mappingID && key.itemID == itemID {
				delete(cache.intents, key)
			}
		}
		for key := range cache.suppressions {
			if key.mappingID == mappingID && key.itemID == itemID {
				delete(cache.suppressions, key)
			}
		}
	}
	for key := range cache.entries {
		if key.mappingID == mappingID && key.itemID == itemID {
			delete(cache.entries, key)
		}
	}
}

// Len returns the current non-expired entry count for bounded diagnostics and
// tests; it does not expose proof contents.
func (cache *playbackProofCache) Len() int {
	if cache == nil || cache.now == nil {
		return 0
	}
	now := cache.now().UTC()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	cache.pruneExpiredLocked(now)
	return len(cache.entries)
}

// pruneExpiredLocked removes expired entries while the caller holds cache.mu.
func (cache *playbackProofCache) pruneExpiredLocked(now time.Time) {
	for key, binding := range cache.sessions {
		if !binding.until.After(now) {
			delete(cache.sessions, key)
		}
	}
	for key, grant := range cache.intents {
		if !grant.source.transferIntentUntil.After(now) {
			delete(cache.intents, key)
		}
	}
	for key, proof := range cache.entries {
		if !proof.ExpiresAt.After(now) {
			delete(cache.entries, key)
		}
	}
	for key, state := range cache.lifecycle {
		if proof, exists := cache.entries[key]; !exists || proof.generation != state.generation {
			delete(cache.lifecycle, key)
		}
	}
	for key, suppression := range cache.suppressions {
		if !suppression.until.After(now) {
			delete(cache.suppressions, key)
		}
	}
}

// recordRevalidationSuppressionsLocked records bounded cold-revalidation
// suppressions for explicitly rejected or stopped sessions. Caller holds cache.mu.
func (cache *playbackProofCache) recordRevalidationSuppressionsLocked(keys []playbackProofKey, now time.Time, ttl time.Duration, reason string) {
	if cache.maxEntries <= 0 || ttl <= 0 {
		return
	}
	if cache.suppressions == nil {
		cache.suppressions = make(map[playbackProofKey]playbackRevalidationSuppression)
	}
	until := now.Add(ttl)
	for _, key := range keys {
		if key.mappingID == "" || key.itemID == "" || key.playSessionID == "" {
			continue
		}
		// 同键的短期停止保护不能提前解除客户端的直播放行拒绝。
		if prior, ok := cache.suppressions[key]; ok && !prior.until.Before(until) {
			continue
		}
		makePlaybackCacheRoomLocked(cache.suppressions, key, cache.maxEntries, func(entry playbackRevalidationSuppression) (time.Time, uint64) {
			return entry.created, entry.sequence
		})
		cache.generation++
		cache.suppressions[key] = playbackRevalidationSuppression{
			reason:   reason,
			created:  now,
			until:    until,
			sequence: cache.generation,
		}
	}
}

// 精确媒体源和缺少媒体源的停止事件都能阻止补查。调用方持有缓存锁。
func (cache *playbackProofCache) revalidationSuppressionLocked(key playbackProofKey, now time.Time) string {
	if entry, ok := cache.suppressions[key]; ok && !now.Before(entry.created) && entry.until.After(now) {
		return entry.reason
	}
	key.mediaSourceID = ""
	if entry, ok := cache.suppressions[key]; ok && !now.Before(entry.created) && entry.until.After(now) {
		return entry.reason
	}
	return ""
}

// invalidateOnDemandItemLocked supersedes internal snapshots only for this
// device. Other devices can finish independently; client observations retain
// their existing authority over the mapping/item and its in-flight requests.
func (cache *playbackProofCache) invalidateOnDemandItemLocked(mappingID, itemID, deviceID string) {
	for guard := range cache.publications {
		if guard.mappingID == mappingID && guard.itemID == itemID && guard.deviceID == deviceID && !guard.client {
			guard.invalidated = true
		}
	}
	for key, proof := range cache.entries {
		if key.mappingID == mappingID && key.itemID == itemID && proof.DeviceID == deviceID {
			delete(cache.entries, key)
		}
	}
}

// makePlaybackCacheRoomLocked bounds each retained store to 64 entries per
// mapping and its existing global capacity. New writes evict the oldest entry
// from their own mapping first, so one mapping cannot flush another's records.
// A new mapping at global capacity evicts the globally oldest entry. Updates
// of an existing key never evict an unrelated entry. The caller holds cache.mu.
// Sequence numbers break timestamp ties, including one batched response.
func makePlaybackCacheRoomLocked[V any](entries map[playbackProofKey]V, incoming playbackProofKey, maxEntries int, observedAt func(V) (time.Time, uint64)) {
	if _, exists := entries[incoming]; exists {
		return
	}
	var oldest, ownOldest playbackProofKey
	var oldestAt, ownOldestAt time.Time
	var oldestSequence, ownOldestSequence uint64
	found, ownCount := false, 0
	for key, entry := range entries {
		at, sequence := observedAt(entry)
		if !found || at.Before(oldestAt) || at.Equal(oldestAt) && sequence < oldestSequence {
			oldest, oldestAt, oldestSequence, found = key, at, sequence, true
		}
		if key.mappingID == incoming.mappingID {
			if ownCount == 0 || at.Before(ownOldestAt) || at.Equal(ownOldestAt) && sequence < ownOldestSequence {
				ownOldest, ownOldestAt, ownOldestSequence = key, at, sequence
			}
			ownCount++
		}
	}
	if ownCount >= maxPlaybackEntriesPerMapping || len(entries) >= maxEntries && ownCount > 0 {
		delete(entries, ownOldest)
	} else if len(entries) >= maxEntries && found {
		delete(entries, oldest)
	}
}

// validPlaybackProof bounds all cache-resident identity and media fields.
func validPlaybackProof(proof PlaybackProof) bool {
	return playbackProofRejectionReason(proof) == ""
}

// playbackProofRejectionReason returns one stable diagnostic for the first
// contract field that prevents a MediaSource from becoming a 115 proof.
func playbackProofRejectionReason(proof PlaybackProof) string {
	switch {
	case !validProofValue(proof.MappingID, maxProofMappingIDBytes, false),
		!validProofValue(proof.ServerID, maxProofServerIDBytes, false),
		!validProofValue(proof.UserID, maxProofUserIDBytes, false),
		!validProofValue(proof.EmbyUserID, maxProofEmbyUserIDBytes, false),
		!validProofValue(proof.DeviceID, maxProofDeviceIDBytes, true),
		!validProofValue(proof.ClientName, maxProofClientNameBytes, true),
		!validProofValue(proof.ItemID, maxProofItemIDBytes, false):
		return "identity_invalid"
	case !validProofValue(proof.MediaSourceID, maxProofMediaSourceIDBytes, false):
		return "media_source_invalid"
	case !validProofValue(proof.PlaySessionID, maxProofPlaySessionIDBytes, false):
		return "play_session_invalid"
	case proof.Path == "":
		return "path_missing"
	case !validProofValue(proof.Path, maxProofPathBytes, false):
		return "path_invalid"
	case !validProofValue(proof.Container, maxProofContainerBytes, true):
		return "container_invalid"
	case !proof.SupportsDirectPlay:
		return "direct_play_unsupported"
	default:
		return ""
	}
}

// validProofValue rejects normalized/control-character variants before a value
// can become part of a cache key or cached media path.
func validProofValue(value string, maxBytes int, allowEmpty bool) bool {
	if value == "" {
		return allowEmpty
	}
	return utf8.ValidString(value) && len(value) <= maxBytes && strings.TrimSpace(value) == value &&
		!strings.ContainsAny(value, "\x00\r\n")
}
