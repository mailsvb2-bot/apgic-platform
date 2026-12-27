package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientcompat"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/growth"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/instant"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/launchconfig"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/legal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/mobile"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/mutation"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/notification"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/privacy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/remoteconfig"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/searchdistribution"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type Options struct {
	CommitSHA                     string
	ReleaseTrack                  string
	Surfaces                      []string
	LaunchConfig                  launchconfig.Config
	ReadinessCheck                func(context.Context) error
	Demand                        *demand.Service
	Growth                        growth.Store
	SearchDistribution            searchdistribution.Store
	GrowthSigningKey              []byte
	Instant                       instant.Store
	InstantEnabled                bool
	LegalAcceptances              legal.AcceptanceStore
	Consents                      privacy.ConsentStore
	ConsentPolicies               map[string]privacy.ConsentPolicy
	Installations                 mobile.InstallationStore
	MobileWorkspaces              mobileWorkspaceStore
	Notifications                 notification.MobileProjectionStore
	ClientMutations               mutation.Store
	DeepLinks                     deepLinkResourceStore
	DeepLinkSigningKey            []byte
	Specialists                   specialist.Store
	OrganizationAuth              organizationAuthorizationStore
	Organizations                 organizationRuntimeStore
	ProductOwnership              productOwnershipStore
	Products                      organizationProductStore
	Academy                       academyStore
	AccountEmailSender            AccountEmailSender
	AccountDevicePairing          accountDevicePairingStore
	ClientPersonal                clientPersonalStore
	AccountDeletionIntake         accountDeletionIntakeStore
	DeletionMFAKey                [32]byte
	ModerationMFAKey              [32]byte
	ConformanceProviderEvents     bool
	BlockSyntheticAccountDeletion bool
	ProviderWebhookKeys           connector.WebhookPublicKeyResolver
	ConsultationProvider          ConsultationProviderStore
	LiveEvents                    LiveEventStore
	LiveEventsEnabled             bool
	LiveMedia                     liveevents.RealMediaProvider
	Finance                       FinanceStore
	FinanceOperations             FinanceOperationsStore
	FinanceMFA                    FinanceMFAStore
	FinanceMFAKey                 [32]byte
	ConsultationJourney           ConsultationJourneyStore
	ConsultationJoin              ConsultationJoinOptions
	ClientSessionKey              []byte
	ClientCompatibilityPolicies   map[clientcompat.Platform]clientcompat.Policy
	RemoteConfigProvider          func(time.Time) (remoteconfig.SignedEnvelope, error)
	Now                           func() time.Time
	PersonaStore                  PersonaStore
	PersonaProvider               connector.PersonaRuntime
	PersonaEnabled                bool
	PersonaProviderInstanceID     string
	PersonaPolicyVersion          string
}

type metaResponse struct {
	Service                    string   `json:"service"`
	ReleaseTrack               string   `json:"release_track"`
	Surfaces                   []string `json:"surfaces"`
	CommitSHA                  string   `json:"commit_sha,omitempty"`
	ConformanceProviderEvents  bool     `json:"conformance_provider_events"`
	BookingReportCompatibility string   `json:"booking_report_compatibility"`
	Time                       string   `json:"time"`
}

type statusResponse struct {
	Status     string `json:"status"`
	ReasonCode string `json:"reason_code,omitempty"`
}

func New(options Options) http.Handler {
	// Normalize typed-nil interfaces before binding a deletion store to
	// sessions or HTTP endpoints. Real store failures remain fail-closed.
	if options.AccountDeletionIntake != nil {
		v := reflect.ValueOf(options.AccountDeletionIntake)
		switch v.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if v.IsNil() {
				options.AccountDeletionIntake = nil
			}
		}
	}
	if options.AccountDevicePairing != nil {
		v := reflect.ValueOf(options.AccountDevicePairing)
		switch v.Kind() {
		case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
			if v.IsNil() {
				options.AccountDevicePairing = nil
			}
		}
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.ReleaseTrack == "" {
		options.ReleaseTrack = "R0"
	}
	if len(options.Surfaces) == 0 {
		options.Surfaces = []string{"WEB", "PWA", "IOS", "ANDROID"}
	}

	mux := http.NewServeMux()
	sli := newRuntimeSLI()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, statusResponse{Status: "ok"})
	})

	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if !launchconfig.Ready(options.LaunchConfig) {
			sli.observeReadiness("not_ready", launchconfig.ReasonConfigRequired)
			writeJSON(w, http.StatusServiceUnavailable, statusResponse{
				Status:     "not_ready",
				ReasonCode: launchconfig.ReasonConfigRequired,
			})
			return
		}
		if options.ReadinessCheck != nil && options.ReadinessCheck(r.Context()) != nil {
			sli.observeReadiness("not_ready", "STORAGE_UNAVAILABLE")
			writeJSON(w, http.StatusServiceUnavailable, statusResponse{
				Status:     "not_ready",
				ReasonCode: "STORAGE_UNAVAILABLE",
			})
			return
		}
		sli.observeReadiness("ready", "")
		writeJSON(w, http.StatusOK, statusResponse{Status: "ready"})
	})

	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(sli.render()))
	})

	mux.HandleFunc("GET /v1/meta", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, metaResponse{
			Service:                    "apgic-api",
			ReleaseTrack:               options.ReleaseTrack,
			Surfaces:                   options.Surfaces,
			CommitSHA:                  options.CommitSHA,
			ConformanceProviderEvents:  options.ConformanceProviderEvents,
			BookingReportCompatibility: "participant-receipts-v1",
			Time:                       options.Now().UTC().Format(time.RFC3339),
		})
	})

	var sessions *clientSessionManager
	var stepUp *stepUpManager
	var sessionConfigErr error
	if len(options.ClientSessionKey) > 0 {
		sessions, sessionConfigErr = newClientSessionManager(options.ClientSessionKey, options.Now)
		if sessionConfigErr == nil {
			// Bind revocation to the actual configured store, not readiness.
			// Missing stores are inert; lookup failures fail closed.
			if deletions, ok := options.AccountDeletionIntake.(clientIdentityDeletionChecker); ok {
				sessions.deletions = deletions
			}
			if restrictions, ok := options.AccountDeletionIntake.(clientIdentityRestrictionChecker); ok {
				sessions.restrictions = restrictions
			}
			if options.AccountDevicePairing != nil {
				sessions.pairedSessions = options.AccountDevicePairing
			}
			stepUp, sessionConfigErr = newStepUpManager(options.ClientSessionKey, options.Now)
		}
	}
	registerDemand(mux, options.Demand, options.Consents, options.ConsentPolicies, sessions, sessionConfigErr, options.ConformanceProviderEvents, options.ProviderWebhookKeys, options.Now, options.BlockSyntheticAccountDeletion)
	registerAccountDeletionIntake(mux, options.AccountDeletionIntake, sessions, stepUp, sessionConfigErr)
	registerClientDeletionFactor(mux, options.AccountDeletionIntake, sessions, stepUp, options.DeletionMFAKey, sessionConfigErr, options.Now)
	registerInstant(mux, options.Instant, sessions, sessionConfigErr, options.InstantEnabled)
	registerConsultationProvider(mux, options.ConsultationProvider, options.ProviderWebhookKeys, sessions, sessionConfigErr)
	if options.LiveEventsEnabled {
		registerLiveEvents(mux, options.LiveEvents, options.ProviderWebhookKeys, sessions, sessionConfigErr, options.Now, options.LiveMedia)
		registerLiveMedia(mux, options.LiveEvents, options.LiveMedia, sessions, sessionConfigErr, options.Now)
	}
	registerFinance(mux, options.Finance, options.ProviderWebhookKeys, sessions, sessionConfigErr)
	registerStoreSubscriptionWebhook(mux, options.Finance, options.ProviderWebhookKeys, options.Now)
	registerFinanceOperations(mux, options.FinanceOperations, sessions, stepUp, sessionConfigErr, options.Now)
	registerFinanceMFA(mux, options.FinanceMFA, sessions, stepUp, options.FinanceMFAKey, sessionConfigErr, options.Now)
	registerConsultationJourney(mux, options.ConsultationJourney, sessions, sessionConfigErr, options.Now)
	registerConsultationJoin(mux, options.ConsultationJoin, sessions, sessionConfigErr, options.Now)
	registerLegalAcceptance(mux, options.LegalAcceptances, sessions, sessionConfigErr, options.Now)
	registerConsents(mux, options.Consents, options.ConsentPolicies, sessions, sessionConfigErr, options.Now)
	registerGrowth(mux, options.Growth, options.GrowthSigningKey, sessions, sessionConfigErr, options.Now)
	registerSearchDistribution(mux, options.SearchDistribution)
	registerMobileCompatibility(mux, options.ClientCompatibilityPolicies)
	registerMobileRemoteConfig(mux, options.RemoteConfigProvider, options.Now)
	registerMobileInstallations(mux, options.Installations, sessions, sessionConfigErr, options.Now)
	registerMobileWorkspaces(mux, options.MobileWorkspaces, sessions, sessionConfigErr, options.Now)
	registerMobileNotifications(mux, options.Notifications, sessions, sessionConfigErr)
	registerMobileCheckoutMutation(mux, options.Demand, options.ClientMutations, sessions, sessionConfigErr, options.ConformanceProviderEvents, options.Now)
	var deepLinkTokens *mobile.DeepLinkTokenManager
	var deepLinkTokenConfigErr error
	if len(options.DeepLinkSigningKey) > 0 {
		deepLinkTokens, deepLinkTokenConfigErr = mobile.NewDeepLinkTokenManager(options.DeepLinkSigningKey)
	}
	registerMobileDeepLinks(mux, options.DeepLinks, options.MobileWorkspaces, deepLinkTokens, deepLinkTokenConfigErr, sessions, sessionConfigErr, options.Now)
	registerPersona(mux, options.PersonaStore, options.PersonaProvider, personaAPIConfig{Enabled: options.PersonaEnabled, ProviderInstanceID: options.PersonaProviderInstanceID, PolicyVersion: options.PersonaPolicyVersion}, sessions, sessionConfigErr)
	registerSpecialist(mux, options.Specialists, sessions, sessionConfigErr)
	registerBookingRescheduleRequests(mux, options.Specialists, sessions, sessionConfigErr)
	registerClientReservationWithdrawal(mux, options.Specialists, sessions, sessionConfigErr)
	registerSpecialistModeration(mux, options.Specialists, sessions, sessionConfigErr, options.Now, options.ModerationMFAKey)
	registerPublicSpecialists(mux, options.Specialists, sessions, sessionConfigErr)
	registerPublicSpecialistOffers(mux, options.Specialists)
	registerSpecialistFeedback(mux, options.Specialists, sessions, sessionConfigErr)
	registerOrganizationAuthorization(mux, options.OrganizationAuth, sessions, sessionConfigErr, options.Now)
	registerOrganizationRuntime(mux, options.Organizations, sessions, sessionConfigErr)
	registerOrganizationProducts(mux, options.Products, sessions, sessionConfigErr, options.Now)
	registerAcademySessionStart(mux, options.Academy, sessions, sessionConfigErr)
	registerAcademy(mux, options.Academy, sessions, sessionConfigErr)
	registerAccountDevicePairing(mux, options.AccountDevicePairing, sessions, sessionConfigErr)
	if emailStore, ok := options.AccountDevicePairing.(accountEmailStore); ok && sessions != nil && sessionConfigErr == nil {
		sessions.emailAccounts = emailStore
		registerAccountEmail(mux, emailStore, options.AccountEmailSender, sessions, options.ModerationMFAKey)
	}
	registerHighRiskProductOwnership(mux, options.ProductOwnership, sessions, stepUp, sessionConfigErr, options.Now)
	registerClientPersonal(mux, options.ClientPersonal, sessions, sessionConfigErr, options.Now)
	return limitRequestBodies(observeRuntimeSLI(mux, sli), maxRequestBodyBytes)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("content-type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
