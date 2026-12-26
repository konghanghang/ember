package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	configpkg "github.com/konghang/ember/backend/internal/config"
	"github.com/konghang/ember/backend/internal/db"
	"github.com/konghang/ember/backend/internal/handlers"
	embyint "github.com/konghang/ember/backend/internal/integrations/emby"
	notifierint "github.com/konghang/ember/backend/internal/integrations/notifier"
	p115integration "github.com/konghang/ember/backend/internal/integrations/p115"
	"github.com/konghang/ember/backend/internal/models"
	p115accountpkg "github.com/konghang/ember/backend/internal/services/p115account"
	"github.com/konghang/ember/backend/internal/services/p115ops"
	"github.com/konghang/ember/backend/internal/services/p115quota"
	"github.com/konghang/ember/backend/internal/services/p115seat"
	"github.com/konghang/ember/backend/internal/services/playbacksource"
	policypkg "github.com/konghang/ember/backend/internal/services/policy"
	"github.com/konghang/ember/backend/internal/services/resourcepoints"
)

type multiCloser []io.Closer

func (closers multiCloser) Close() error {
	var firstErr error
	for _, closer := range closers {
		if closer == nil {
			continue
		}
		if err := closer.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

type appHandlers struct {
	p115QR              *handlers.P115QRHandler
	submissions         *handlers.ResourceSubmissionHandler
	closer              io.Closer
	auth                *handlers.AuthHandler
	user                *handlers.UserHandler
	redemptionCode      *handlers.RedemptionCodeHandler
	setting             *handlers.SettingHandler
	config              *handlers.ConfigHandler
	adminAPIKey         *handlers.AdminAPIKeyHandler
	subscription        *handlers.SubscriptionHandler
	media               *handlers.MediaHandler
	system              *handlers.SystemHandler
	tmdb                *handlers.TMDBHandler
	ranking             *handlers.RankingHandler
	session             *handlers.SessionHandler
	device              *handlers.DeviceHandler
	payment             *handlers.PaymentHandler
	telegram            *handlers.TelegramHandler
	telegramModeration  *handlers.TelegramModerationHandler
	telegramSelfService *handlers.TelegramSelfServiceHandler
	internalAdmin       *handlers.InternalAdminHandler
	tvCalendar          *handlers.TVCalendarHandler
	playbackHistory     *handlers.PlaybackHistoryHandler
	playbackProfile     *handlers.UserPlaybackProfileHandler
	mediaQuality        *handlers.MediaQualityHandler
	mediaGap            *handlers.MediaGapHandler
	p115Account         *handlers.P115AccountHandler
	p115TransferTask    *handlers.P115TransferTaskHandler
	p115UserAccount     *handlers.P115UserAccountHandler
	p115Seat            *handlers.P115SeatHandler
	mediaLibraryOrder   *handlers.MediaLibraryOrderHandler
}

func newAppHandlers() (*appHandlers, error) {
	p115integration.SetCookieProxyProvider(configpkg.NewConfigService().P115ProxyURL)
	return newAppHandlersWithP115Validator(p115integration.NewCookieProvider())
}

// newAppHandlersWithP115Validator builds the handler graph with an explicit 115 validation boundary.
func newAppHandlersWithP115Validator(validator p115integration.CredentialValidator) (*appHandlers, error) {
	leaseStore, leaseCloser := p115quota.NewLeaseStoreFromURL(os.Getenv("REDIS_URL"))
	timezoneName := configpkg.NewConfigService().GetString("CRON_TIMEZONE")
	businessTimezone, timezoneErr := time.LoadLocation(timezoneName)
	if timezoneErr != nil {
		if leaseCloser != nil {
			_ = leaseCloser.Close()
		}
		return nil, fmt.Errorf("初始化 115 配额时区失败: %w", timezoneErr)
	}
	p115AccountService, err := p115accountpkg.NewServiceWithLeaseStore(
		db.DB,
		os.Getenv("CONFIG_ENCRYPTION_KEY"),
		validator,
		leaseStore,
		businessTimezone,
	)
	if err != nil {
		if leaseCloser != nil {
			_ = leaseCloser.Close()
		}
		return nil, fmt.Errorf("初始化 115 账号服务失败: %w", err)
	}
	p115AccountService.SetTransferUsageReader(p115ops.TransferUsageReader())
	sourceStore, sourceCloser := playbacksource.NewRedisStoreFromURL(os.Getenv("REDIS_URL"))
	submissionService := resourcepoints.New(db.DB, os.Getenv("CONFIG_ENCRYPTION_KEY"), businessTimezone, p115integration.NewShareClient(), func(ctx context.Context) (string, p115integration.Credential, error) {
		active, err := p115AccountService.PeekActiveCredentialByRole(ctx, models.P115AccountRoleSource)
		return active.Credential.AccountID, active.Credential, err
	}).WithLibraries(policypkg.NewService(embyint.GetSharedService())).WithNotifier(notifierint.GetSharedBotNotifier())
	qr := p115accountpkg.NewQRBinding(p115AccountService, os.Getenv("REDIS_URL"), os.Getenv("CONFIG_ENCRYPTION_KEY"), p115integration.NewQRLoginClient())
	return &appHandlers{
		p115QR:              &handlers.P115QRHandler{Service: qr},
		submissions:         &handlers.ResourceSubmissionHandler{Service: submissionService},
		closer:              multiCloser{leaseCloser, sourceCloser, qr},
		auth:                handlers.NewAuthHandler(),
		user:                handlers.NewUserHandler(),
		redemptionCode:      handlers.NewRedemptionCodeHandler(),
		setting:             handlers.NewSettingHandler(),
		config:              handlers.NewConfigHandler(),
		adminAPIKey:         handlers.NewAdminAPIKeyHandler(),
		subscription:        handlers.NewSubscriptionHandler(),
		media:               handlers.NewMediaHandler(),
		system:              handlers.NewSystemHandler(),
		tmdb:                handlers.NewTMDBHandler(),
		ranking:             handlers.NewRankingHandler(),
		session:             handlers.NewSessionHandlerWithSourceStore(sourceStore),
		device:              handlers.NewDeviceHandler(),
		payment:             handlers.NewPaymentHandler(),
		telegram:            handlers.NewTelegramHandler(),
		telegramModeration:  handlers.NewTelegramModerationHandler(),
		telegramSelfService: handlers.NewTelegramSelfServiceHandler(p115AccountService),
		internalAdmin:       handlers.NewInternalAdminHandler(),
		tvCalendar:          handlers.NewTVCalendarHandler(),
		playbackHistory:     handlers.NewPlaybackHistoryHandler(),
		playbackProfile:     handlers.NewUserPlaybackProfileHandler(),
		mediaQuality:        handlers.NewMediaQualityHandler(),
		mediaGap:            handlers.NewMediaGapHandler(),
		p115Account:         handlers.NewP115AccountHandler(p115AccountService),
		p115TransferTask:    handlers.NewP115TransferTaskHandler(p115ops.NewTransferTaskService()),
		p115UserAccount:     handlers.NewP115UserAccountHandler(p115AccountService),
		p115Seat:            handlers.NewP115SeatHandler(p115seat.NewService(timezoneName).WithUsage(leaseStore, os.Getenv("CONFIG_ENCRYPTION_KEY"))),
		mediaLibraryOrder:   handlers.NewMediaLibraryOrderHandler(policypkg.GetSharedDefaultViewOrderService()),
	}, nil
}
