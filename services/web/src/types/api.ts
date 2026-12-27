export type UserRole = 'admin' | 'user'
export type PlanGroup = string
export type MediaType = 'MOVIE' | 'TV'
export type SubscriptionStatus = 'PENDING' | 'APPROVED' | 'REJECTED' | 'INGESTED' | 'EXPIRED'
export type SubscriptionReviewSource = 'MANUAL' | 'AUTO_QUOTA'
export type P115PlaybackMode = 'personal' | 'system'

export interface ManagedPlanGroup {
  watchRetentionEnabled?: boolean
  watchRetentionDays?: number
  watchRetentionMinMinutes?: number

 entitlementRank?: number | null
  key: string
  name: string
  description?: string
  isDefault: boolean
  sortOrder: number
  subscriptionAutoApproveDailyLimit?: number
  p115PlaybackMode: P115PlaybackMode
  p115SeatHostEnabled?: boolean
  p115PlaybackAccountId?: string
  p115PlaybackAccountAlias?: string
  p115TransferHourlyLimit: number
  p115TransferDailyLimit: number
  planCount?: number
  userCount?: number
  followingUserCount?: number
  mediaLibraryCount?: number
  embyPolicyTemplateConfigured?: boolean
  policySyncStatus?: EmbyPolicySyncStatus
}

export interface MediaLibraryOption {
  id: string
  name: string
  type: string
  itemCount?: number
}

/** 全局默认媒体库顺序；libraries 已按展示顺序排列（已保存顺序在前，未保存的库追加在末尾）。 */
export interface DefaultMediaLibraryOrder {
  configured: boolean
  libraries: MediaLibraryOption[]
}

export interface DefaultMediaLibraryOrderApplyPreview {
  affectedUserCount: number
}

export type DefaultMediaLibraryOrderApplyState = 'idle' | 'running' | 'completed'

export interface DefaultMediaLibraryOrderApplyFailure {
  userId: string
  username: string
  error: string
}

/** 默认顺序批量应用的最近一次状态，进度只保存在 API 进程内存。 */
export interface DefaultMediaLibraryOrderApplyStatus {
  status: DefaultMediaLibraryOrderApplyState
  total: number
  completed: number
  failed: number
  startedAt?: string
  finishedAt?: string
  failures: DefaultMediaLibraryOrderApplyFailure[]
}

export type EmbyPolicySyncStatus = 'pending' | 'processing' | 'synced' | 'partial_failed' | 'failed' | 'out_of_sync'

export type PlanGroupMediaLibraryUpdateMode = 'deferred' | 'batch'

export interface EmbyPolicySyncBatchCreated {
  batchId: string
  affectedUserCount: number
  status: EmbyPolicySyncStatus
}

export interface PlanGroupMediaLibraryUpdateResult {
  mode: PlanGroupMediaLibraryUpdateMode
  batchId?: string
  affectedUserCount: number
  status: EmbyPolicySyncStatus
  outOfSyncUserCount?: number
}

export interface EmbyPolicySyncFailedUser {
  userId: string
  username?: string
  embyId?: string
  error: string
}

export interface EmbyPolicySyncBatchDetail {
  id: string
  planGroupKey?: string
  reason: string
  status: EmbyPolicySyncStatus
  totalCount: number
  pendingCount: number
  processingCount: number
  syncedCount: number
  failedCount: number
  failedUsers?: EmbyPolicySyncFailedUser[]
  createdAt: string
  updatedAt: string
  finishedAt?: string | null
}

export interface PlanGroupMediaLibrarySettings {
  planGroupKey: PlanGroup
  planGroupName: string
  libraries: MediaLibraryOption[]
  libraryCount: number
  affectedUserCount: number
}

export interface PlanGroupEmbyPolicyTemplate {
  planGroupKey: PlanGroup
  planGroupName: string
  simultaneousStreamLimit: number
  enableContentDownloading: boolean
  enableLiveTvAccess: boolean
  enableSyncTranscoding: boolean
  enableAudioPlaybackTranscoding: boolean
  enableVideoPlaybackTranscoding: boolean
  enablePlaybackRemuxing: boolean
  enableRemoteAccess: boolean
  affectedUserCount: number
}

export interface PlanGroupEmbyPolicyTemplateUpdateRequest {
  simultaneousStreamLimit: number
  enableContentDownloading: boolean
  enableLiveTvAccess: boolean
  enableSyncTranscoding: boolean
  enableAudioPlaybackTranscoding: boolean
  enableVideoPlaybackTranscoding: boolean
  enablePlaybackRemuxing: boolean
  enableRemoteAccess: boolean
}

export interface UserMediaLibraryItem {
  id: string
  name: string
  type: string
  itemCount?: number
  inGroupTemplate: boolean
  enabled: boolean
}

export interface UserMediaLibrarySettings {
  userId: string
  embyId?: string
  planGroup: PlanGroup
  planGroupName: string
  customized: boolean
  libraries: UserMediaLibraryItem[]
  templateCount: number
  enabledCount: number
  policySyncStatus: EmbyPolicySyncStatus
  pendingSyncTaskId?: string
}

export interface UserMediaLibraryOrderItem {
  id: string
  name: string
  type: string
}

/** 用户首页媒体库顺序，以 Emby 实时返回为准。 */
export interface UserMediaLibraryOrder {
  libraries: UserMediaLibraryOrderItem[]
}

export interface MediaLibrarySyncPreviewResult {
  excludedLibraryIds?: string[]
  planGroupKey: PlanGroup
  totalUsers: number
  scannedUsers: number
  consistent: boolean
  candidates: MediaLibrarySyncCandidate[]
  differenceUsers: MediaLibrarySyncDifferenceUser[]
  failedItems: MediaLibrarySyncFailedItem[]
}

export interface MediaLibrarySyncCandidate {
  libraryIds: string[]
  libraries: MediaLibraryOption[]
  userCount: number
  sourceUserIds: string[]
}

export interface MediaLibrarySyncDifferenceUser {
  userId: string
  username: string
  embyId: string
  libraryIds: string[]
  libraries: MediaLibraryOption[]
}

export interface MediaLibrarySyncFailedItem {
  userId?: string
  username?: string
  embyId?: string
  error: string
}

export interface MediaLibrarySyncApplyRequest {
  libraryIds: string[]
  preferenceUserIds?: string[]
}

export interface MediaLibrarySyncApplyResult {
  batchId: string
  affectedUserCount: number
  status: EmbyPolicySyncStatus
  failedItems?: MediaLibrarySyncFailedItem[]
}

export interface LoginCredentials {
  username: string
  password: string
  turnstileToken?: string
}

export interface RegisterRequest {
  username: string
  password: string
  email: string
  emailCode?: string
  code?: string
}

export interface UserInfo {
  resourceAccessGranted?: boolean
  isOperator?: boolean
  permissions?: string[]
  hasIndependentApproval?: boolean
  telegramIdMasked?: string
  embyBound?: boolean
  id: string
  username: string
  role: UserRole
  email?: string
  embyId?: string
  embyAccessDisabled?: boolean
  embyDisabled?: boolean
  telegramId?: number
  planGroup?: PlanGroup | null
  planGroupName?: string | null
  effectivePlanGroup?: PlanGroup
  effectivePlanGroupName?: string
  isPlanGroupMissing?: boolean
  isUsingDefaultPlanGroup?: boolean
  isExpired?: boolean
  mediaLibraryPreferenceCustomized?: boolean
  mediaLibraryTemplateCount?: number
  mediaLibraryEnabledCount?: number
  policySyncStatus?: EmbyPolicySyncStatus
  policySyncBatchStatus?: EmbyPolicySyncStatus
  policySyncBatchId?: string
  expiresAt?: string
  isActive: boolean
  passwordResetRequired?: boolean
  createdAt: string
}

export type ConsoleAccountLinkIcon = 'notify' | 'group' | 'wiki'

export interface ConsoleAccountLink {
  key: string
  title: string
  description: string
  url: string
  icon: ConsoleAccountLinkIcon
  sortOrder: number
}

export interface LoginResponse {
  token: string
  user: UserInfo
  isExpired?: boolean
}

export interface LoginProtectionConfig {
  turnstileLoginEnabled: boolean
  turnstileSiteKey: string
  turnstileExpectedHostname: string
  telegramLoginEnabled?: boolean
  telegramBotUsername?: string
}

export interface TelegramLoginPayload {
  id: number
  firstName?: string
  lastName?: string
  username?: string
  photoUrl?: string
  authDate: number
  hash: string
}

export interface RegisterResponse {
  token: string
  user: UserInfo
  policySyncStatus?: EmbyPolicySyncStatus
}

export interface PaginationQuery {
  page?: number
  pageSize?: number
}

export type SubmissionStatus = 'pending' | 'transferring' | 'transfer_failed' | 'needs_review' | 'awaiting_import' | 'rejected' | 'approved'

export interface Submission {
  id: string
  userId: string
  username?: string
  title: string
  mediaType: 'movie' | 'tv' | 'other'
  tmdbId?: number
  note?: string
  source: 'web' | 'telegram'
  status: SubmissionStatus
  basePoints: number
  bonusPoints?: number
  awardedPoints?: number
  bonusLimit?: number
  reviewNote?: string
  createdAt: string
  updatedAt: string
  duplicateTmdb?: boolean
  canReview?: boolean
  shareUrl?: string
  password?: string
  items?: { id: string; name: string; isDir: boolean; size: number }[]
  attemptId?: string
  selectedIds?: string[]
  receivedIds?: string[]
  failedIds?: string[]
  transferError?: string
}

export type SubmissionActionResult = Pick<Submission, 'id' | 'status' | 'attemptId' | 'receivedIds' | 'failedIds' | 'transferError' | 'awardedPoints'>

export type LibraryGrantStatus = 'active' | 'expired' | 'revoked'
export type LibrarySyncStatus = 'awaiting_expiry' | 'pending' | 'processing' | 'synced' | 'failed' | 'unknown'

export interface LibraryMember {
  libraryId: string
  libraryName: string
  libraryType: string
}

interface PackageTerms {
  libraryName: string
  configVersion: number
  pointsPerMonth: number
  description: string
  sortOrder: number
  enabled: boolean
}

export interface HiddenLibraryConfig extends PackageTerms {
  libraryIds: string[]
  confirmedActiveCount?: number
}

interface HiddenLibrary extends PackageTerms {
  /** 目录与授权层均使用稳定包 ID，成员才是 Emby 库。 */
  libraryId: string
  members: LibraryMember[]
  unavailable: boolean
}

export interface ManagedHiddenLibrary extends HiddenLibrary {
  activeCount?: number
}

export interface RedeemableLibrary extends HiddenLibrary {
  included: boolean
  ownedLibraryIds: string[]
  projectedExpiresAt: string
  expiresAt?: string
  status: LibraryGrantStatus | 'none'
  version: number
}

export interface LibraryCatalog {
  data: RedeemableLibrary[]
  durationDays: number
  balance: number
  businessTimezone: string
  eligible: boolean
  enabled: boolean
  syncStatus: LibrarySyncStatus
}

export interface LibraryRedemption {
  configVersion: number
  pointsPerMonth: number
  durationDays: number
  version: number
  idempotencyKey: string
}

export interface GrantReceipt {
  id: string
  libraryId: string
  version: number
  expiresAt: string
  syncStatus: LibrarySyncStatus
}

export interface LibraryGrant extends GrantReceipt {
  userId: string
  username: string
  libraryName: string
  status: LibraryGrantStatus
  revokeReason?: string
}

export interface LibraryGrantPage {
  data: LibraryGrant[]
  page: number
  pageSize: number
  total: number
  totalPages: number
  businessTimezone: string
}

export interface PointEntry {
  redemption?: {
    libraryName: string
    durationDays: number
    expiresAt: string
    members?: LibraryMember[]
  }
  id: string
  delta: number
  balanceAfter: number
  reasonType: 'submission_approved' | 'admin_adjust' | 'hidden_library_redeem'
  refId: string
  basePoints?: number
  bonusPoints?: number
  createdAt: string
}

export interface PointPage {
  userId: string
  balance: number
  businessTimezone: string
  data: PointEntry[]
  total: number
  page: number
  pageSize: number
  totalPages: number
}

export interface PointAdjustment {
  delta: number
  reason: string
  idempotencyKey: string
}

export interface SubmissionPage {
  businessTimezone: string
  data: Submission[]
  total: number
  page: number
  pageSize: number
  totalPages: number
}

export interface PersonalSubmissionPage extends SubmissionPage {
  remaining: number
  dailyLimit: number
  basePoints: number
  enabled: boolean
}

export interface SubmitResourceRequest {
  shareText: string
  title: string
  mediaType: Submission['mediaType']
  password?: string
  tmdbId?: number
  note?: string
  basePoints: number
}

export interface ReconcileSubmissionRequest {
  attemptId: string
  receivedIds: string[]
  failedIds: string[]
  evidence: string
}

export interface OperationLog {
  id: number
  operatorId: string
  operatorName: string
  operatorRole: string
  source: 'web' | 'bot' | 'api_key'
  action: string
  targetType: string
  targetId: string
  targetName: string
  beforeData?: Record<string, unknown>
  afterData?: Record<string, unknown>
  pointDetails?: {
    userId: string
    delta: number
    balanceAfter: number
    basePoints?: number
    bonusPoints?: number
    ledgerId: string
  }
  issueDetails?: {
    count: number
    registrationPlanGroup: string
    validityType: 'duration' | 'permanent'
    defaultDays: number
    maxUses: number
    expiresAt?: string | null
    codeIds?: string[]
  }
  reason?: string
  result: 'success' | 'failed' | 'denied' | 'accepted'
  errorMessage?: string
  traceId: string
  createdAt: string
}

export interface OperationLogQuery extends PaginationQuery {
  operator?: string
  action?: string
  target?: string
  from?: string
  to?: string
  result?: OperationLog['result'] | ''
}

export interface UserListQuery extends PaginationQuery {
  role?: UserRole | 'operator' | ''
  search?: string
  expiresAfter?: string
  embyStatus?: 'available' | 'disabled' | 'unlinked' | ''
  planGroup?: PlanGroup | ''
  entitlementGroup?: PlanGroup | ''
}

export interface UserListResponse {
  data: UserInfo[]
  total: number
  page: number
  pageSize: number
}

export interface UpdateAdminUserRequest {
  reason?: string
  extendDays?: number
  operationId?: string
  email?: string
  isActive?: boolean
  planGroup?: PlanGroup
  expiresAt?: string
  clearExpiresAt?: boolean
}

export interface CreateAdminUserRequest {
  username: string
  email: string
  password: string
  planGroup: PlanGroup
  neverExpire?: boolean
  expiresAt?: string
}

// 兑换码校验接口返回的可兑换内容摘要
export interface RedemptionCodeValidation {
  validityType: 'duration' | 'permanent'
  defaultDays: number
  registrationPlanGroupName: string | null
}

export interface RedemptionCode {
  validityType: 'duration' | 'permanent'
  legacyInvalidated?: boolean
  id: string
  code: string
  maxUses: number
  usedCount: number
  defaultDays: number
  registrationPlanGroup: PlanGroup
  registrationPlanGroupName?: string | null
  expiresAt?: string | null
  createdAt: string
  notes?: string
}

export interface RedemptionCodeListResponse {
  data: RedemptionCode[]
  total: number
  page: number
  pageSize: number
  totalPages: number
}

export type RedemptionCodeStatusFilter = 'active' | 'expired' | 'exhausted'

export interface RedemptionCodeListQuery extends PaginationQuery {
  showAll?: boolean
  code?: string
  status?: RedemptionCodeStatusFilter | ''
  registrationPlanGroup?: PlanGroup | ''
}

export interface CreateRedemptionCodeRequest {
  validityType: 'duration' | 'permanent'
  maxUses: number
  defaultDays: number
  registrationPlanGroup: PlanGroup
  expiresAt?: string | null
  notes?: string
}

export interface CreateRedemptionCodesBatchRequest extends CreateRedemptionCodeRequest {
  count: number
}

export interface CreateRedemptionCodesBatchResponse {
  data: RedemptionCode[]
  count: number
}

export interface UpdateRedemptionCodeRequest {
  validityType: 'duration' | 'permanent'
  maxUses: number
  defaultDays: number
  registrationPlanGroup: PlanGroup
  expiresAt?: string | null
  notes?: string
}

export interface Redemption {
  validityType: 'duration' | 'permanent'
  id: string
  userId: string
  code: string
  days: number
  createdAt: string
  username?: string
}

export interface RedemptionListResponse {
  data: Redemption[]
  total: number
  page: number
  pageSize: number
  totalPages: number
}

export interface AdminRedemptionQuery extends PaginationQuery {
  userId?: string
  username?: string
  code?: string
}

export interface PlaybackHistoryQuery extends PaginationQuery {
  userId?: string
  username?: string
  keyword?: string
  startDate?: string
  endDate?: string
}

export interface PlaybackHistoryItem {
  userId: string
  username: string
  itemName: string
  itemType: string
  playedAt: string
  deviceName: string
  clientName: string
  playDuration: number
  playDurationFormatted: string
}

export interface PlaybackHistoryResponse {
  data: PlaybackHistoryItem[]
  total: number
  page: number
  pageSize: number
}

/** 用户端「正在播放」播放方式；空字符串表示未知 */
export type NowPlayingPlayMethod = 'DirectPlay' | 'DirectStream' | 'Transcode' | ''

/** 用户端「正在播放」来源类型 */
export type NowPlayingSourceType = 'local' | 'p115' | 'emby'

/** 用户端当前播放会话（GET /profile/now-playing），ticks 单位为 100ns */
export interface NowPlayingSession {
  itemName: string
  itemType: string
  seriesName?: string
  seasonNumber?: number
  episodeNumber?: number
  productionYear?: number
  positionTicks: number
  runTimeTicks: number
  isPaused: boolean
  deviceName: string
  clientName: string
  playMethod: NowPlayingPlayMethod
  sourceType: NowPlayingSourceType
  remoteEndpoint: string
}

export interface NowPlayingResponse {
  data: NowPlayingSession[]
}

/** 用户端播放历史查询（GET /profile/playback-history），后端固定使用当前登录用户 */
export interface UserPlaybackHistoryQuery extends PaginationQuery {
  keyword?: string
  startDate?: string
  endDate?: string
}

export interface UserPlaybackHistoryItem {
  itemName: string
  itemType: string
  playedAt: string
  deviceName: string
  clientName: string
  playDuration: number
  playDurationFormatted: string
}

export interface UserPlaybackHistoryResponse {
  data: UserPlaybackHistoryItem[]
  total: number
  page: number
  pageSize: number
}

export type PlaybackProfileRange = 'today' | '7d' | '30d' | '90d' | 'all' | 'custom'

export interface PlaybackProfileQuery {
  range?: PlaybackProfileRange
  startDate?: string
  endDate?: string
}

export interface PlaybackProfileHourlyBucket {
  hour: number
  count: number
}

export interface PlaybackProfileDeviceBucket {
  deviceName: string
  count: number
  duration: number
  durationFormatted: string
}

export interface PlaybackProfileClientBucket {
  clientName: string
  count: number
  duration: number
  durationFormatted: string
}

export interface PlaybackProfileBadge {
  id: string
  name: string
  description: string
}

export interface UserPlaybackProfile {
  userId: string
  username: string
  range: PlaybackProfileRange
  totalPlayCount: number
  totalPlayDuration: number
  totalPlayDurationFormatted: string
  activeDays: number
  averagePlayDuration: number
  averagePlayDurationFormatted: string
  lastPlayedAt: string | null
  hourlyDistribution: PlaybackProfileHourlyBucket[]
  deviceDistribution: PlaybackProfileDeviceBucket[]
  clientDistribution: PlaybackProfileClientBucket[]
  badges: PlaybackProfileBadge[]
  recentRecords: PlaybackHistoryItem[]
}

export interface PlaybackProfileResponse {
  data: UserPlaybackProfile
}

export type PlaybackProfileListSortBy = 'totalDuration' | 'playCount' | 'activeDays' | 'lastPlayedAt'
export type PlaybackProfileListSortOrder = 'asc' | 'desc'

export interface PlaybackProfileListQuery extends PaginationQuery {
  range?: PlaybackProfileRange
  startDate?: string
  endDate?: string
  keyword?: string
  sortBy?: PlaybackProfileListSortBy
  sortOrder?: PlaybackProfileListSortOrder
}

export interface PlaybackProfileListItem {
  userId: string
  username: string
  range: PlaybackProfileRange
  totalPlayCount: number
  totalPlayDuration: number
  totalPlayDurationFormatted: string
  activeDays: number
  lastPlayedAt: string | null
  peakHour: number | null
  peakHourLabel: string
  badges: PlaybackProfileBadge[]
}

export interface PlaybackProfileListSummary {
  userCount: number
  totalPlayCount: number
  totalPlayDuration: number
  totalPlayDurationFormatted: string
}

export interface PlaybackProfileListResponse {
  data: PlaybackProfileListItem[]
  total: number
  page: number
  pageSize: number
  summary: PlaybackProfileListSummary
}

export interface MediaQualityLibrary {
  id: string
  name: string
  type: string
  itemCount: number
}

export interface MediaQualityResolutionItem {
  resolution: string
  count: number
}

export interface MediaQualityCodecItem {
  codec: string
  count: number
}

export interface MediaQualityHDRItem {
  type: string
  count: number
}

export interface MediaQualityLowItem {
  id: string
  groupId?: string
  name: string
  itemType: 'Movie' | 'Series'
  itemCount: number
  posterItemId: string
  resolution: string
  codec: string
  bitrate: number
}

export interface MediaQualityLowDetailItem {
  id: string
  groupId: string
  groupName: string
  itemType: string
  name: string
  posterItemId: string
  resolution: string
  codec: string
  bitrate: number
  season?: number
  episode?: number
}

export interface MediaQualityFailedLibrary {
  libraryId: string
  libraryName: string
  error: string
}

export interface MediaQualityReport {
  resolutionDistribution: MediaQualityResolutionItem[]
  codecDistribution: MediaQualityCodecItem[]
  hdrDistribution: MediaQualityHDRItem[]
  lowQualityItems: MediaQualityLowItem[]
  failedLibraries?: MediaQualityFailedLibrary[]
  lowQualityTotal: number
  page: number
  pageSize: number
  scanAt: string
}

export type MediaGapStatus = 'MISSING' | 'SEARCHED' | 'REQUESTED' | 'INGESTED' | 'IGNORED' | 'DISPATCH_FAILED'
export type MediaGapIgnoreReasonCode = 'manual' | 'season_not_activated'

export type MediaGapCategory = 'MIDDLE' | 'TAIL' | 'COMPILATION' | 'NUMBERING' | 'REVIEW' | 'UNKNOWN'
export type MediaGapCategoryFilter = MediaGapCategory | 'ACTIONABLE'
export type MediaGapCategoryCounts = Partial<Record<MediaGapCategoryFilter, number>>

export interface MediaGapReviewRequest {
  decision: 'CONFIRM' | 'RESTORE'
  expectedUpdatedAt: string
}

export interface MediaGapListQuery extends PaginationQuery {
  category?: MediaGapCategoryFilter
  sort?: 'priority'
  keyword?: string
  status?: MediaGapStatus | 'OPEN' | 'ALL' | ''
  airDateFrom?: string
  airDateTo?: string
}

export interface MediaGapSearchCandidate {
  id: string
  title: string
  subtitle?: string
  source?: string
  site?: string
  size?: string
  seeders?: number
  publishDate?: string
  language?: string
  releaseGroup?: string
  episodeRange?: string
  matchReason?: string
  description?: string
  payload?: Record<string, unknown>
}

export interface MediaGapSearchSnapshot {
  candidates: MediaGapSearchCandidate[]
  searchedAt?: string
  source?: string
  query?: string
}

export type MediaGapGroupedSortMode = 'priority' | 'missing' | 'updated' | 'requested' | 'name'

export interface MediaGapGroupedQuery extends Omit<MediaGapListQuery, 'sort'> {
  sort?: MediaGapGroupedSortMode
}

export interface MediaGapDispatchSnapshot {
  candidateId?: string
  title?: string
  source?: string
  site?: string
  requestedAt?: string
  status?: string
}

export interface MediaGapItem {
  id: string
  tmdbId?: string
  embySeriesId?: string
  seriesName: string
  season: number
  episode: number
  airDate?: string
  status: MediaGapStatus
  category?: MediaGapCategory | ''
  categoryReason?: string
  inventoryCount?: number
  maxEpisode?: number
  airedThrough?: number
  runtimeMinutes?: number
  reviewDecision?: MediaGapReviewRequest['decision'] | ''
  searchSnapshot?: MediaGapSearchSnapshot | string | null
  dispatchSnapshot?: MediaGapDispatchSnapshot | string | null
  lastDispatchError?: string | null
  lastScannedAt?: string
  lastSearchedAt?: string
  requestedAt?: string
  ingestedAt?: string
  ignoredAt?: string
  ignoreReasonCode?: MediaGapIgnoreReasonCode
  ignoreReason?: string
  createdAt: string
  updatedAt: string
}

export interface MediaGapListResponse {
  categoryCounts?: MediaGapCategoryCounts
  data: MediaGapItem[]
  total: number
  page: number
  pageSize: number
}

export interface MediaGapGroupedSeason {
  season: number
  gaps: MediaGapItem[]
}

export interface MediaGapGroupedSeries {
  key: string
  seriesName: string
  tmdbId?: string
  embySeriesId?: string
  gaps: MediaGapItem[]
  seasons: MediaGapGroupedSeason[]
  totalGaps: number
  missingCount: number
  searchedCount: number
  requestedCount: number
  dispatchFailedCount?: number
  ingestedCount: number
  ignoredCount: number
  latestUpdatedAt?: string
}

export interface MediaGapGroupedSummary {
  missingCount: number
  searchedCount: number
  requestedCount: number
  dispatchFailedCount?: number
  ingestedCount: number
  ignoredCount: number
}

export interface MediaGapGroupedResponse {
  categoryCounts?: MediaGapCategoryCounts
  data: MediaGapGroupedSeries[]
  total: number
  itemTotal: number
  page: number
  pageSize: number
  summary: MediaGapGroupedSummary
}

export interface MediaGapSearchResult {
  mediaGap?: MediaGapItem
  candidates: MediaGapSearchCandidate[]
  searchedAt?: string
  source?: string
}

export interface MediaGapDispatchRequest {
  retry?: boolean
  expectedUpdatedAt?: string
  candidateId: string
  candidate?: MediaGapSearchCandidate
  candidatePayload?: Record<string, unknown>
}

export interface MediaGapDeleteResponse {
  deletedCount: number
  message?: string
}

export interface MediaGapIgnoreRequest {
  reason?: string
}

export interface MediaGapActionResponse {
  mediaGap?: MediaGapItem
  message?: string
}

export interface MediaGapScanRequest {
  tmdbId?: string
  stockOnly?: boolean
  force?: boolean
}

export type MediaGapScanState = 'idle' | 'running' | 'succeeded' | 'partial' | 'failed'

export interface MediaGapScanStatus {
  seriesNotFound?: boolean
  failures?: Array<{ tmdbId: string; seriesName: string; season?: number; reason: string; stockOnly?: boolean }>
  scanId?: string
  scope?: 'all' | 'series'
  status: MediaGapScanState
  running: boolean
  startedAt?: string
  finishedAt?: string
  count?: number
  scannedSeries?: number
  skippedSeries?: number
  examinedEpisodes?: number
  created?: number
  updated?: number
  ingested?: number
  error?: string
  message?: string
}

export interface MediaGapScanResponse {
  started?: boolean
  async?: boolean
  scope?: 'all' | 'series'
  scanId?: string
  status?: MediaGapScanState
  running?: boolean
  count?: number
  message?: string
}

export interface RedeemCodeRequest {
  code: string
}

export interface RedeemCodeResponse {
  validityType: 'duration' | 'permanent'
  message: string
  days: number
  expiresAt: string | null
}

export interface TelegramBindCodeResponse {
  code: string
  expiresAt: string
  botUsername?: string
  deepLink?: string
}

export interface RegistrationModeResponse {
  mode: 'open' | 'invite'
  defaultTrialDays?: number
  emailVerification?: boolean
  allowedEmailDomains?: string[]
}

export type ConfigValueType = 'string' | 'secret' | 'boolean' | 'integer' | 'url' | 'enum' | 'json_list'
export type ConfigSource = 'database' | 'env' | 'default' | 'unset'
export type ConfigEmptyValueMode = 'not_allowed' | 'disable' | 'fallback' | 'inherit'
export type ConfigRiskLevel = 'none' | 'info' | 'warning' | 'critical'

export interface ConfigOption {
  label: string
  value: string
}

export interface AdminConfigItem {
  key: string
  group: string
  groupLabel: string
  label: string
  description: string
  type: ConfigValueType
  placeholder?: string
  multiline: boolean
  editable: boolean
  sensitive: boolean
  restartRequired: boolean
  allowEmpty: boolean
  emptyValueMode: ConfigEmptyValueMode
  emptyValueHint?: string
  readOnlyHint?: string
  missingValueHint?: string
  missingValueLevel: ConfigRiskLevel
  fallbackHint?: string
  minValue?: number
  maxValue?: number
  options?: ConfigOption[]
  source: ConfigSource
  hasValue: boolean
  maskedValue?: string
  value?: string
  error?: string
}

export interface AdminConfigListResponse {
  data: AdminConfigItem[]
}

export type P115AccountRole = 'source' | 'playback'
export type P115AccountStatus = 'pending' | 'active' | 'expired' | 'error' | 'cooling_down' | 'revoked'
export type P115AuthMode = 'legacy_cookie'

export interface P115BoundPlanGroup {
  key: string
  name: string
}

export interface P115QRDevices {
  data: { value: string; label: string }[]
  defaultDevice: string
}

export interface P115QRInput {
  accountId?: string
  role?: P115AccountRole
  alias?: string
  userAgent?: string
  embyPathPrefix?: string
  sourceRootId?: string
}

export interface P115QRResult {
  sessionId: string
  status: 'waiting' | 'scanned' | 'verifying' | 'confirm_change' | 'committing' | 'completed' | 'cancelled' | 'expired' | 'failed'
  expiresAt: string
  png?: string
  previous?: string
  next?: string
  accountId?: string
}

export interface P115Account {
  enableRequested?: boolean
  configVersion?: number
  id: string
  role: P115AccountRole
  alias: string
  authMode: P115AuthMode
  providerUserId?: string
  appType: string
  userAgent: string
  embyPathPrefix?: string
  sourceRootId?: string
  targetParentId?: string
  targetParentPath?: string
  maxConcurrentStreams?: number
  usageAvailable?: boolean
  reservedStreams?: number | null
  activeStreams?: number | null
  occupiedStreams?: number | null
  status: P115AccountStatus
  enabled: boolean
  lastValidatedAt?: string
  lastSucceededAt?: string
  cooldownUntil?: string
  lastErrorCode?: string
  lastErrorMessage?: string
  cleanupCapacityGb?: number
  transferUsageBytes?: number
  lastCleanupAt?: string
  lastCleanupDeletedCount?: number
  boundPlanGroups?: P115BoundPlanGroup[]
  createdAt: string
  updatedAt: string
}

export interface P115AccountListResponse {
  data: P115Account[]
}

export interface CreateP115AccountRequest {
  role: P115AccountRole
  alias: string
  cookie: string
  appType?: string
  userAgent: string
  embyPathPrefix?: string
  sourceRootId?: string
  targetParentId?: string
}

export interface ReplaceP115AccountCookieRequest {
  confirmation?: string
  cookie: string
  appType?: string
}

export interface UpdateP115SourceLocationRequest {
  accountId?: string
  configVersion?: number
  embyPathPrefix: string
  sourceRootId: string
}

export interface UpdateP115PlaybackConfigRequest {
  accountId?: string
  configVersion?: number
  targetParentPath: string
  maxConcurrentStreams: number
}

/** 容量上限写请求；null 表示清除上限（不清理），字段必须显式提交。 */
export interface UpdateP115CleanupCapacityRequest {
  cleanupCapacityGb: number | null
}

export interface P115ValidationResult {
  valid: boolean
  account: P115Account
}

export type P115TransferTaskStatus = 'pending' | 'initializing' | 'challenging' | 'verifying' | 'succeeded' | 'failed'

/** 转存任务筛选条件；日期为业务时区自然日（YYYY-MM-DD），结束日期包含当天。 */
export interface P115TransferTaskFilter {
  username?: string
  status?: P115TransferTaskStatus
  playbackAccountId?: string
  sourceAccountId?: string
  startDate?: string
  endDate?: string
}

export interface P115TransferTaskQuery extends P115TransferTaskFilter, PaginationQuery {}

export interface P115TransferTask {
  id: string
  userId?: string
  username?: string
  sourceAccountId: string
  sourceAccountAlias: string
  playbackAccountId: string
  playbackAccountAlias: string
  fileName: string
  size: number
  status: P115TransferTaskStatus
  attemptCount: number
  lastErrorCode?: string
  startedAt: string
  completedAt?: string
  lastAccessedAt?: string
}

export interface P115TransferTaskListResponse {
  data: P115TransferTask[]
  total: number
  page: number
  pageSize: number
}

export interface P115TransferFailureSummaryItem {
  code: string
  count: number
}

export interface P115TransferFailureSummaryResponse {
  data: P115TransferFailureSummaryItem[]
}

export interface P115SeatAvailability {
  serviceable: boolean
  unavailableReason: string
}

export interface P115Passenger extends P115SeatAvailability {
  seatId: string
  username: string
  joinedAt: string
  canEnd: boolean
}

export interface P115SeatInvite {
  id: string
  expiresAt: string
}

export interface CreatedP115SeatInvite extends P115SeatInvite {
  inviteCode: string
  businessTimezone: string
}

export interface P115SeatHost extends P115SeatAvailability {
  businessTimezone: string
  hostEnabled: boolean
  sharingEnabled: boolean
  sharingVersion?: string
  canEnable: boolean
  canJoin: boolean
  maxConcurrentStreams: number
  capacity: number
  availableSeats: number
  ownerStreamLimit: number
  occupiedStreams: number | null
  passengerCount: number
  passengers: P115Passenger[]
  invites: P115SeatInvite[]
}

export interface AdminP115SeatHost extends P115SeatHost {
  hostUserId: string
  hostName: string
}

export interface P115Seat extends P115SeatAvailability {
  businessTimezone: string
  seatNumber?: string
  seatId?: string
  isPassenger: boolean
  hostName?: string
  joinedAt?: string
  passengerCount: number
}

export interface PersonalP115Account {
  enableRequested?: boolean
  configVersion?: number
  directoryVerified?: boolean
  id: string
  providerUserId?: string
  appType: string
  targetParentPath?: string
  maxConcurrentStreams?: number
  effectiveMaxConcurrentStreams?: number
  simultaneousStreamLimit?: number
  p115PlaybackMode?: P115PlaybackMode
  transferHourlyLimit?: number
  transferDailyLimit?: number
  status: P115AccountStatus
  enabled: boolean
  usageAvailable: boolean
  reservedStreams: number | null
  activeStreams: number | null
  occupiedStreams: number | null
  userReservedStreams?: number | null
  userActiveStreams?: number | null
  userOccupiedStreams?: number | null
  transferPending?: number | null
  transferHourlyUsed?: number | null
  transferDailyUsed?: number | null
  lastValidatedAt?: string
  lastSucceededAt?: string
  cooldownUntil?: string
  lastErrorCode?: string
  cleanupCapacityGb?: number
  transferUsageBytes?: number
  lastCleanupAt?: string
  lastCleanupDeletedCount?: number
  createdAt: string
  updatedAt: string
}

export interface PersonalP115ValidationResult {
  valid: boolean
  account: PersonalP115Account
}

export interface PersonalP115Usage {
  p115PlaybackMode: P115PlaybackMode
  usageAvailable: boolean
  userReservedStreams: number | null
  userActiveStreams: number | null
  userOccupiedStreams: number | null
  transferPending: number | null
  transferHourlyUsed: number | null
  transferHourlyLimit: number
  transferDailyUsed: number | null
  transferDailyLimit: number
}

export interface AdminExternalApiKeyStatus {
  configured: boolean
}

export interface AdminExternalApiKeyCreated extends AdminExternalApiKeyStatus {
  apiKey: string
}

export interface AdminExternalApiKeyStatusResponse {
  data: AdminExternalApiKeyStatus
}

export interface AdminExternalApiKeyCreatedResponse {
  data: AdminExternalApiKeyCreated
}

export interface UpdateAdminConfigRequest {
  value?: string
}

export interface ConfigGroupTestDetail {
  target: string
  success: boolean
  message: string
}

export interface ConfigGroupTestResult {
  success: boolean
  message: string
  details: ConfigGroupTestDetail[]
}

export interface Subscription {
  id: string
  userId?: string
  retryFromId?: string | null
  type: MediaType
  name: string
  tmdbId: string
  season: number
  posterPath?: string
  status: SubscriptionStatus
  note?: string
  mpError?: string | null
  rejectReason?: string | null
  reviewSource?: SubscriptionReviewSource | null
  ingestProgress?: string | null
  reviewedAt?: string | null
  ingestedAt?: string | null
  createdAt: string
  user?: {
    username: string
    email: string
  }
}

export interface SubscriptionListQuery extends PaginationQuery {
  status?: SubscriptionStatus
}

export interface CreateSubscriptionRequest {
  type: MediaType
  name: string
  tmdbId: string
  season?: number
  posterPath?: string
  note?: string
  confirmExisting?: boolean
}

export type SubscriptionExistingMatchType = 'movie' | 'series' | 'season' | 'unknown'

export interface SubscriptionExistingSummary {
  matchType: SubscriptionExistingMatchType
  embyItemId?: string
  message: string
  availableSeasons?: number[]
  episodeCount?: number
  detectionFailed?: boolean
}

export interface CheckExistingSubscriptionRequest {
  type: MediaType
  tmdbId: string
  season?: number
}

export interface CheckExistingSubscriptionResponse {
  existsInLibrary: boolean
  detectionFailed?: boolean
  existingSummary?: SubscriptionExistingSummary
}

export interface CreateSubscriptionResponse {
  success: boolean
  subscriptionId?: string
  status?: SubscriptionStatus
  autoApproved?: boolean
  confirmationRequired?: boolean
  detectionFailed?: boolean
  existingSummary?: SubscriptionExistingSummary
}

export interface ResubmitSubscriptionRequest {
  note: string
  confirmExisting?: boolean
}

export interface ResubmitSubscriptionResponse {
  success: boolean
  subscriptionId?: string
  status?: SubscriptionStatus
  autoApproved?: boolean
  confirmationRequired?: boolean
  detectionFailed?: boolean
  existingSummary?: SubscriptionExistingSummary
  subscription?: Subscription
}

export interface SubscriptionManualSearchRequest {
  season?: number
}

export interface SubscriptionManualCandidate {
  id: string
  title: string
  description?: string
  publishDate?: string
  site?: string
  size?: number
  seeders?: number
  isPack?: boolean
  matchMode?: string
  tags?: string[]
  payload?: Record<string, unknown>
}

export interface SubscriptionManualSearchResult {
  subscription: Subscription
  source: string
  query: string
  matchMode: string
  candidates: SubscriptionManualCandidate[]
}

export interface SubscriptionManualDispatchRequest {
  candidate?: SubscriptionManualCandidate
  candidatePayload?: Record<string, unknown>
  season?: number
}

export interface SubscriptionManualDispatchResult {
  subscription: Subscription
  accepted: boolean
  message?: string
}

export interface TmdbTVSeasonOptions {
  id: number
  name: string
  numberOfSeasons: number
  seasons: number[]
}

export interface TmdbTVSeasonOptionsResponse {
  data: TmdbTVSeasonOptions
}

export type TVCalendarStatus = 'ready' | 'missing' | 'upcoming' | 'today'
export type TVCalendarWeekOffset = -1 | 0 | 1

export interface TVCalendarItem {
  id: string
  tmdbId: string
  season: number
  episode: number
  airDate: string
  episodeName: string
  status: TVCalendarStatus
  embyItemId?: string
  showName: string
  posterUrl?: string
}

export interface TVCalendarWeeklyItem {
  tmdbId: string
  seriesId?: string
  showName: string
  posterUrl?: string
  season: number
  episode: string
  airDate: string
  status: TVCalendarStatus
  episodeName?: string
  overview?: string
}

export interface TVCalendarWeeklyDay {
  date: string
  weekdayCn: string
  isToday: boolean
  items: TVCalendarWeeklyItem[]
}

export interface TVCalendarWeeklyData {
  dateRange: string
  days: TVCalendarWeeklyDay[]
}

// ==================== 付费方案 ====================
export interface PlanBenefit {
 planGroupName?: string
 planGroup: PlanGroup
 validityType: 'duration' | 'permanent'
 durationDays?: number
}

export interface WatchRetention {
 days: number
 minMinutes: number
 state: 'waiting' | 'grace' | 'checking' | 'invalidated' | 'expired' | 'suspended'
 firstCheckAt?: string
}

export interface UserEntitlement {
 isCurrent?: boolean
 watchRetention?: WatchRetention
 watchRetentionInvalidatedAt?: string
 userId: string
 planGroup: PlanGroup
 planGroupName: string
 validityType: 'duration' | 'permanent'
 expiresAt: string | null
}

export interface Plan {
 validityType: 'duration' | 'permanent'
 purchasable?: boolean
 purchaseReason?: string
  id: string
  name: string
  description: string
  days: number
  price: number
  currency: string
  planGroup: PlanGroup
  planGroupName?: string
  isActive: boolean
  sortOrder: number
  createdAt: string
  updatedAt: string
}

export interface CreatePlanRequest {
 validityType: 'duration' | 'permanent'
  name: string
  description?: string
  days?: number
  price: number
  currency?: string
  planGroup: PlanGroup
  sortOrder?: number
}

export interface UpdatePlanRequest {
 validityType?: 'duration' | 'permanent'
  name?: string
  description?: string
  days?: number
  price?: number
  currency?: string
  planGroup?: PlanGroup
  isActive?: boolean
  sortOrder?: number
}

export interface CreatePlanGroupRequest {
  watchRetentionEnabled?: boolean
  watchRetentionDays?: number
  watchRetentionMinMinutes?: number

  key: string
  name: string
  description?: string
  isDefault?: boolean
  sortOrder?: number
  subscriptionAutoApproveDailyLimit?: number
  p115PlaybackMode?: P115PlaybackMode
  p115SeatHostEnabled?: boolean
  p115PlaybackAccountId?: string
  p115TransferHourlyLimit?: number
  p115TransferDailyLimit?: number
}

export interface UpdatePlanGroupRequest {
  watchRetentionEnabled?: boolean
  watchRetentionDays?: number
  watchRetentionMinMinutes?: number

  name?: string
  description?: string
  isDefault?: boolean
  sortOrder?: number
  subscriptionAutoApproveDailyLimit?: number
  p115PlaybackMode?: P115PlaybackMode
  p115SeatHostEnabled?: boolean
  p115PlaybackAccountId?: string
  p115TransferHourlyLimit?: number
  p115TransferDailyLimit?: number
}

export type PaymentStatus = 'pending' | 'completed' | 'expired' | 'failed' | 'paid_review' | 'resolved'

export interface Payment {
 benefits?: PlanBenefit[]
 manualReviewReason?: string
 resolution?: string
 resolutionNote?: string
 paidAt?: string
 resolvedAt?: string
  id: string
  userId: string
  planId: string
  stripeSessionId: string
  stripePaymentIntentId?: string
  amount: number
  currency: string
  days: number
  status: PaymentStatus
  expiresAt?: string
  createdAt: string
  updatedAt: string
  username?: string
  planName?: string
}

export interface PaymentListResponse {
  data: Payment[]
  total: number
  page: number
  pageSize: number
  totalPages: number
}

export interface AdminPaymentQuery extends PaginationQuery {
  userId?: string
  planId?: string
  status?: PaymentStatus | ''
}

export interface PlanListResponse {
  data: Plan[]
  total: number
  page: number
  pageSize: number
  totalPages: number
}

export interface CheckoutResponse {
  url: string
}

export interface SystemInfoResponse {
  success: boolean
  info: {
    userCount: number
    activeUserCount: number
    redemptionCodeCount: number
  }
}

export interface EmbyConfigResponse {
  success: boolean
  url: string
  gatewayUrl?: string
  configured?: boolean
}

export interface MediaStats {
  movieCount: number
  seriesCount: number
  episodeCount: number
}

export interface MediaStatsResponse {
  success: boolean
  data: MediaStats | null
  configured?: boolean
}

// ==================== 最近入库 ====================
export interface LatestMediaItem {
  id: string
  name: string
  type: 'Movie' | 'Series'
  productionYear: number
  dateCreated: string
  communityRating?: number
  officialRating?: string
  overview?: string
  childCount: number
}

export interface LatestMediaResponse {
  success: boolean
  data: LatestMediaItem[]
  configured?: boolean
  bound?: boolean
}

// 与 services/api internal/handlers/system.go CheckExpiredUsers 的 gin.H 响应一致；
// 后端不返回 message 字段。
export interface CronCheckResponse {
  success: boolean
  disabledCount: number
  totalExpired: number
  processed: number
  errors: string[]
}

export interface TmdbSearchItem {
  id: number
  title: string
  originalTitle?: string
  overview?: string
  posterPath?: string
  releaseDate?: string
  mediaType?: string
}

export interface TmdbSearchResponse {
  data: TmdbSearchItem[]
  total: number
}

export interface TmdbSelection {
  tmdbId: string
  name: string
  posterPath?: string
}

// AdminInfo 是 UserInfo 的类型别名
// 后端使用统一的 User 模型，通过 role 字段区分 admin 和 user
export type AdminInfo = UserInfo

// ==================== 管理员 Emby 绑定 ====================
export interface AdminEmbyUserOption {
  embyId: string
  name: string
  hasPassword: boolean
  boundUsername?: string
  boundToCurrent: boolean
  available: boolean
}

export interface AdminEmbyUserListResponse {
  data: AdminEmbyUserOption[]
}

export interface AdminEmbyBindingRequest {
  embyId: string
}

export interface AdminEmbyBindingResponse {
  embyId: string
  embyUsername: string
}

// ==================== 播放排行 ====================
export type RankingPeriod = 'daily' | 'weekly'
export type RankingCategory = 'media_movie' | 'media_episode'

export interface RankingItem {
  rank: number
  itemKey: string
  itemName: string
  playCount: number
  duration: number // 秒
}

export interface RankingResponse {
  period: RankingPeriod
  batchId?: string
  snapshotAt?: string
  periodStart: string
  periodEnd: string
  cutoffAt: string
  movies: RankingItem[]
  episodes: RankingItem[]
}

export interface RankingLibraryAllowlistSettings {
  allowAll: boolean
  libraryIds: string[]
  invalidLibraryIds?: string[]
  libraries: MediaLibraryOption[]
}

export type RankingPreviewResponse = RankingResponse
export type RankingHistoryResponse = RankingResponse

// ==================== 活跃会话 ====================
export interface ActiveNowPlayingItem {
  name: string
  id: string
  type: string // "Movie" | "Episode"
  mediaType: string
  runTimeTicks: number // ticks（÷10000000=秒）
  seriesName?: string // 仅 Episode
  indexNumber?: number // 集号，仅 Episode
  parentIndexNumber?: number // 季号，仅 Episode
  productionYear?: number
}

export interface ActivePlayState {
  positionTicks: number // ticks
  isPaused: boolean
  isMuted: boolean
  playMethod: string // "DirectPlay" | "DirectStream" | "Transcode"
}

export type ActivePlaybackSourceType =
  | 'p115_transfer'
  | 'p115_reuse'
  | 'local'
  | 'emby_strm'
  | 'emby_direct'

export interface ActivePlaybackSource {
  type: ActivePlaybackSourceType | string
  accountOwner?: 'personal' | 'system' | 'current_user' | 'shared' | 'seat_host' | string
  cacheHit?: boolean
}

export interface ActiveSession {
  id: string
  userId: string
  userName: string
  client: string
  deviceName: string
  deviceId: string
  remoteEndpoint: string
  applicationVersion: string
  lastActivityDate: string
  nowPlayingItem?: ActiveNowPlayingItem
  playState?: ActivePlayState
  playbackSource?: ActivePlaybackSource
}

// ==================== 设备管理 ====================
export interface DeviceItem {
  canLogout?: boolean
  deviceId: string
  deviceName: string
  clientName: string
  userId?: string
  userName?: string
  embyUserId?: string
  isActive: boolean
  isBlacklisted: boolean
  blacklistReason?: string
  lastActivityDate?: string
  applicationVersion?: string
  remoteEndpoint?: string
}

export interface DeviceListQuery extends PaginationQuery {
  userId?: string
  clientName?: string
  isBlacklisted?: boolean
}

export interface DeviceListResponse {
  data: DeviceItem[]
  total: number
  page: number
  pageSize: number
  totalPages: number
}

export interface ClientBlacklist {
  id: string
  clientName: string
  reason?: string
  createdAt: string
}

export interface DeviceAction {
  id: string
  deviceId?: string
  userId?: string
  clientName?: string
  action: string
  note?: string
  createdAt: string
}

export interface DeviceStats {
  clientDistribution: Array<{
    clientName: string
    count: number
  }>
  topDevices: Array<{
    deviceName: string
    count: number
  }>
  blacklistedClientCount: number
  activeSessionCount: number
}

type TelegramVerificationSource = 'direct' | 'join_request'

export interface PublicGroupVerificationInfo {
  source?: TelegramVerificationSource
  status: string
  displayName: string
  expiresAt: string
  turnstileSiteKey: string
  requireInitData: boolean
}

export interface TelegramKeywordReplyButton {
  text: string
  url: string
}

export type TelegramKeywordMatchType = 'exact' | 'contains' | 'regex'

export interface TelegramKeywordRule {
  id: string
  name: string
  matchType: TelegramKeywordMatchType
  pattern: string
  replyText: string
  replyButtons: TelegramKeywordReplyButton[]
  cooldownSeconds: number
  deleteAfterSeconds: number
  priority: number
  enabled: boolean
  createdAt: string
  updatedAt: string
}

export interface UpsertTelegramKeywordRulePayload {
  name: string
  matchType: TelegramKeywordMatchType
  pattern: string
  replyText: string
  replyButtons: TelegramKeywordReplyButton[]
  cooldownSeconds: number
  deleteAfterSeconds: number
  priority: number
  enabled: boolean
}

export interface TelegramGroupVerification {
  id: string
  source?: TelegramVerificationSource
  chatId: number
  telegramUserId: number | null
  telegramUserIdMasked?: string
  telegramUsername: string
  telegramDisplayName: string
  promptMessageId?: number | null
  status: string
  resolvedByTelegramId?: number | null
  expiresAt: string
  resolvedAt?: string | null
  createdAt: string
}

export interface TelegramGroupBan {
  canUnban?: boolean
  id: string
  chatId: number
  telegramUserId: number | null
  telegramUserIdMasked?: string
  telegramUsername: string
  telegramDisplayName: string
  source: string
  reason: string
  operatorTelegramId?: number | null
  operatorName: string
  expiresAt?: string | null
  status: string
  unbannedAt?: string | null
  unbannedBy: string
  createdAt: string
}
