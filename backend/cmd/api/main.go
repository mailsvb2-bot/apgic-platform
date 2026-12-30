package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientcompat"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/communication"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/growth"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/launchconfig"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents/ucr"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/mobile"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/privacy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/remoteconfig"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

// canonicalEnvironment is shared by persistence readiness and supply-mode
// selection, so supported case/whitespace variants cannot boot test commerce.
func canonicalEnvironment(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

// growthSigningKeyFromEnvironment prevents silent false-green deployments.
// No public acquisition endpoint is advertised as usable without an explicit
// capability opt-in and a sufficiently strong first-party signing key.
func growthSigningKeyFromEnvironment() ([]byte, error) {
	enabled := strings.TrimSpace(os.Getenv("APGIC_GROWTH_ENABLED"))
	secret := strings.TrimSpace(os.Getenv("APGIC_GROWTH_SIGNING_KEY"))
	switch enabled {
	case "", "0":
		if secret != "" {
			return nil, fmt.Errorf("APGIC_GROWTH_SIGNING_KEY supplied without APGIC_GROWTH_ENABLED=1")
		}
		return nil, nil
	case "1":
		key := []byte(secret)
		if _, err := growth.NewSigner(key); err != nil {
			return nil, fmt.Errorf("enabled Growth requires an independent 32-byte signing key: %w", err)
		}
		return key, nil
	default:
		return nil, fmt.Errorf("APGIC_GROWTH_ENABLED must be 0 or 1")
	}
}

func main() {
	var readinessCheck func(context.Context) error
	var storage *runtimepostgres.Checker
	var ledgerStore demand.LedgerStore
	var journeyStore demand.JourneyStore
	// A lowercase/space-padded PRODUCTION value must never select the
	// conformance fixture while RequiresDatabase already treats it as live.
	environment := canonicalEnvironment(os.Getenv("APGIC_ENVIRONMENT"))
	releaseTrack := envOr("APGIC_RELEASE_TRACK", "R0")
	clientSessionKey := []byte(os.Getenv("APGIC_CLIENT_SESSION_KEY"))
	var deletionMFAKey [32]byte
	if encoded := strings.TrimSpace(os.Getenv("APGIC_DELETION_MFA_KEY_BASE64")); encoded != "" {
		decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(decoded) != len(deletionMFAKey) {
			log.Fatal("APGIC deletion MFA encryption key must be a separate base64-encoded 32-byte secret")
		}
		copy(deletionMFAKey[:], decoded)
	}

	growthSigningKey, err := growthSigningKeyFromEnvironment()
	if err != nil {
		log.Fatalf("APGIC Growth configuration failed: %v", err)
	}
	deepLinkSigningKey := []byte(os.Getenv("APGIC_DEEPLINK_SIGNING_KEY"))
	var moderationMFAKey [32]byte
	if encoded := strings.TrimSpace(os.Getenv("APGIC_MODERATION_MFA_KEY_BASE64")); encoded != "" {
		decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(decoded) != len(moderationMFAKey) {
			log.Fatal("APGIC moderation MFA key must be a separate base64-encoded 32-byte secret")
		}
		copy(moderationMFAKey[:], decoded)
	}
	var financeMFAKey [32]byte
	if encoded := strings.TrimSpace(os.Getenv("APGIC_MFA_ENCRYPTION_KEY_BASE64")); encoded != "" {
		decoded, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(decoded) != len(financeMFAKey) {
			log.Fatal("APGIC MFA key must be a separately managed base64-encoded 32-byte secret")
		}
		copy(financeMFAKey[:], decoded)
	}
	clientCompatibilityPolicies, err := clientCompatibilityPoliciesFromEnvironment(environment)
	if err != nil {
		log.Fatalf("APGIC mobile compatibility configuration failed: %v", err)
	}
	remoteConfigProvider, err := remoteConfigProviderFromEnvironment(environment)
	if err != nil {
		log.Fatalf("APGIC remote config configuration failed: %v", err)
	}
	// R9 remains explicitly disabled until provider credentials and staging proof exist.
	liveEventsEnabled := os.Getenv("APGIC_LIVE_EVENTS_ENABLED") == "1"
	if liveEventsEnabled && !runtimepostgres.RequiresDatabase(environment) {
		log.Fatal("R9 live events require canonical PostgreSQL storage")
	}
	var ucrMedia *ucr.Client
	if liveEventsEnabled {
		ucrMedia, err = ucr.NewFromEnvironment()
		if err != nil {
			log.Fatalf("R9 communication provider configuration invalid: %v", err)
		}
		if ucrMedia == nil {
			log.Fatal("R9 live events require an authenticated communication provider")
		}
	}
	providerWebhookKeys, err := providerWebhookKeysFromEnvironment()
	if err != nil {
		log.Fatalf("APGIC provider webhook public-key configuration failed: %v", err)
	}
	consentPolicies, err := consentPoliciesFromEnvironment(environment)
	if err != nil {
		log.Fatalf("APGIC consent policy configuration failed: %v", err)
	}
	if releaseTrack != "R0" {
		if _, err := mobile.NewDeepLinkTokenManager(deepLinkSigningKey); err != nil {
			log.Fatalf("APGIC deep-link signing configuration failed for %s: %v", releaseTrack, err)
		}
	}
	if runtimepostgres.RequiresDatabase(environment) {
		if err := httpapi.ValidateClientSessionKey(clientSessionKey); err != nil {
			log.Fatalf("APGIC client session configuration failed: %v", err)
		}
		var err error
		storage, err = runtimepostgres.Open(context.Background(), os.Getenv("APGIC_DATABASE_URL"))
		if err != nil {
			log.Fatalf("APGIC PostgreSQL readiness failed: %v", err)
		}
		defer storage.Close()
		readinessCheck = storage.Ready
		if liveEventsEnabled {
			baseReady := readinessCheck
			readinessCheck = func(ctx context.Context) error {
				if err := baseReady(ctx); err != nil {
					return err
				}
				if err := storage.LiveEventsReady(ctx); err != nil {
					return err
				}
				return ucrMedia.TransportReady(ctx)
			}
		}
		ledgerStore = storage
		journeyStore = storage
	}
	var personaProvider connector.PersonaRuntime
	personaEnabled := os.Getenv("APGIC_PERSONA_ENABLED") == "1"
	if personaEnabled {
		var personaErr error
		personaProvider, personaErr = connector.NewHTTPPersonaRuntime(
			os.Getenv("APGIC_PERSONA_PROVIDER_ORIGIN"), os.Getenv("APGIC_PERSONA_PROVIDER_TOKEN"),
			os.Getenv("APGIC_PERSONA_TRANSPORT_HOSTS"))
		if personaErr != nil || storage == nil || strings.TrimSpace(os.Getenv("APGIC_PERSONA_PROVIDER_INSTANCE_ID")) == "" || strings.TrimSpace(os.Getenv("APGIC_PERSONA_POLICY_VERSION")) == "" {
			log.Fatalf("APGIC persona enabled without approved runtime/storage/provider/policy: %v", personaErr)
		}
	}
	var demandService *demand.Service
	if journeyStore != nil {
		var err error
		if environment == "PRODUCTION" {
			// Production must never mint the four preapproved demo
			// specialists, bookable slots or synthetic economic offers.
			demandService, err = demand.NewLiveServiceWithStoresAndSpecialists(nil, ledgerStore, journeyStore, storage)
		} else {
			demandService, err = demand.NewConformanceServiceWithStoresAndSpecialists(nil, ledgerStore, journeyStore, storage)
		}
		if err != nil {
			log.Fatalf("APGIC journey hydration failed: %v", err)
		}
	} else {
		demandService = demand.NewConformanceServiceWithLedgerStore(nil, ledgerStore)
	}

	if model := strings.TrimSpace(os.Getenv("APGIC_LOCAL_INTENT_MODEL")); model != "" {
		interpreter, err := connector.NewLocalIntentInterpreter(model)
		if err != nil {
			log.Fatal("APGIC local intent model configuration invalid")
		}
		demandService.ConfigureSemanticInterpreter(interpreter)
	}

	var roomIssuer communication.RoomIssuer
	joinURL := strings.TrimSpace(os.Getenv("APGIC_COMM_ISSUER_URL"))
	joinToken := os.Getenv("APGIC_COMM_ISSUER_TOKEN")
	joinOrigin := strings.TrimSpace(os.Getenv("APGIC_COMM_JOIN_ORIGIN"))
	if os.Getenv("APGIC_COMM_UCR_TEST_ENABLED") == "1" {
		if environment != "STAGING" || storage == nil || joinURL != "" || joinToken != "" || joinOrigin != "" {
			log.Fatal("R3 UCR consultation test adapter requires isolated staging, canonical PostgreSQL and no alternate issuer")
		}
		// Do not register another media engine or a second booking owner.
		// Explicit staging opt-in allows the two-party acceptance harness to
		// exercise real grant issuance; signed lifecycle remains a separate gate.
		consultationUCR := ucrMedia
		if consultationUCR == nil {
			consultationUCR, err = ucr.NewFromEnvironment()
			if err != nil || consultationUCR == nil {
				log.Fatal("R3 UCR consultation transport configuration invalid")
			}
		}
		roomIssuer, err = consultationUCR.ConsultationIssuer(strings.TrimSpace(os.Getenv("APGIC_COMM_JOIN_PROVIDER_INSTANCE_ID")))
		if err != nil || strings.TrimSpace(os.Getenv("APGIC_COMM_JOIN_POLICY_VERSION")) == "" {
			log.Fatal("R3 UCR consultation provider or policy configuration invalid")
		}
		if !liveEventsEnabled {
			baseReady := readinessCheck
			readinessCheck = func(ctx context.Context) error {
				if err := baseReady(ctx); err != nil {
					return err
				}
				return consultationUCR.TransportReady(ctx)
			}
		}
	} else if joinURL != "" || joinToken != "" || joinOrigin != "" {
		roomIssuerConfig, err := communication.NewHTTPRoomIssuer(joinURL, joinToken, joinOrigin)
		if err != nil {
			log.Fatalf("APGIC communication provider connector configuration invalid: %v", err)
		}
		roomIssuer = roomIssuerConfig
	}
	// R5 execution is opt-in only after independent legal/policy approval.
	// A missing or invalid signing key must never silently authorize erasure.
	var deletionRuntime *runtimepostgres.DeletionRuntime
	deletionPolicyPath := strings.TrimSpace(os.Getenv("APGIC_DELETION_SIGNED_POLICY_FILE"))
	deletionApprovalPublic := strings.TrimSpace(os.Getenv("APGIC_DELETION_APPROVAL_PUBLIC_KEY_BASE64"))
	deletionProvidersPath := strings.TrimSpace(os.Getenv("APGIC_DELETION_PROVIDERS_FILE"))
	if deletionPolicyPath != "" || deletionApprovalPublic != "" || deletionProvidersPath != "" {
		if storage == nil || deletionPolicyPath == "" || deletionApprovalPublic == "" {
			log.Fatal("R5 deletion execution requires PostgreSQL, a signed policy and an independent approval public key")
		}
		approvedDocument, err := os.ReadFile(deletionPolicyPath)
		if err != nil {
			log.Fatalf("R5 deletion policy cannot be read: %v", err)
		}
		approvalPublicKey, err := base64.StdEncoding.Strict().DecodeString(deletionApprovalPublic)
		if err != nil || len(approvalPublicKey) != ed25519.PublicKeySize {
			log.Fatal("R5 deletion approval Ed25519 public key is invalid")
		}
		var providerDocument []byte
		if deletionProvidersPath != "" {
			providerDocument, err = os.ReadFile(deletionProvidersPath)
			if err != nil {
				log.Fatalf("R5 deletion provider configuration cannot be read: %v", err)
			}
		}
		deletionRuntime, err = runtimepostgres.NewDeletionRuntime(storage, approvedDocument,
			ed25519.PublicKey(approvalPublicKey), os.Getenv("APGIC_RETENTION_POLICY_VERSION"), providerDocument)
		if err != nil {
			log.Fatalf("R5 deletion execution is not approved or configured: %v", err)
		}
	} else if runtimepostgres.RequiresDatabase(environment) {
		log.Print("R5 account deletion: awaiting independent retention approval; execution disabled, requests remain durable")
	}
	if deletionRuntime != nil {
		go func() {
			if err := deletionRuntime.Cycle(context.Background()); err != nil {
				log.Printf("R5 deletion cycle deferred: %v", err)
			}
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if err := deletionRuntime.Cycle(context.Background()); err != nil {
					log.Printf("R5 deletion cycle deferred: %v", err)
				}
			}
		}()
	}
	handler := httpapi.New(httpapi.Options{
		CommitSHA:                     os.Getenv("APGIC_COMMIT_SHA"),
		ConformanceProviderEvents:     !runtimepostgres.RequiresDatabase(environment) && os.Getenv("APGIC_CONFORMANCE_PROVIDER_EVENTS") == "1",
		BlockSyntheticAccountDeletion: runtimepostgres.RequiresDatabase(environment),
		ProviderWebhookKeys:           providerWebhookKeys,
		ConsultationProvider:          storage,
		LiveEvents:                    storage,
		LiveEventsEnabled:             liveEventsEnabled,
		LiveMedia:                     ucrMedia,
		Finance:                       financeStore(storage),
		FinanceOperations:             financeOperationsStore(storage),
		FinanceMFA:                    financeMFAStore(storage),
		FinanceMFAKey:                 financeMFAKey,
		ConsultationJourney:           storage,
		ConsultationJoin: httpapi.ConsultationJoinOptions{
			Store: storage, Issuer: roomIssuer,
			ProviderInstanceID: os.Getenv("APGIC_COMM_JOIN_PROVIDER_INSTANCE_ID"),
			PolicyVersion:      os.Getenv("APGIC_COMM_JOIN_POLICY_VERSION"),
		},
		PersonaStore:                storage,
		PersonaProvider:             personaProvider,
		PersonaEnabled:              personaEnabled,
		PersonaProviderInstanceID:   os.Getenv("APGIC_PERSONA_PROVIDER_INSTANCE_ID"),
		PersonaPolicyVersion:        os.Getenv("APGIC_PERSONA_POLICY_VERSION"),
		ReleaseTrack:                releaseTrack,
		Demand:                      demandService,
		Instant:                     storage,
		InstantEnabled:              os.Getenv("APGIC_DUTY_NOW_ENABLED") == "1",
		Growth:                      storage,
		SearchDistribution:          storage,
		GrowthSigningKey:            growthSigningKey,
		ClientSessionKey:            clientSessionKey,
		ClientCompatibilityPolicies: clientCompatibilityPolicies,
		RemoteConfigProvider:        remoteConfigProvider,
		ReadinessCheck:              readinessCheck,
		LegalAcceptances:            storage,
		Consents:                    storage,
		ConsentPolicies:             consentPolicies,
		Installations:               storage,
		MobileWorkspaces:            storage,
		Notifications:               storage,
		ClientMutations:             storage,
		DeepLinks:                   storage,
		DeepLinkSigningKey:          deepLinkSigningKey,
		Specialists:                 storage,
		OrganizationAuth:            storage,
		Organizations:               storage,
		ProductOwnership:            storage,
		Products:                    storage,
		Academy:                     storage,
		AccountDevicePairing:        storage,
		AccountEmailSender:          httpapi.NewAccountEmailSender(os.Getenv("APGIC_SMTP_ADDRESS"), os.Getenv("APGIC_SMTP_USERNAME"), os.Getenv("APGIC_SMTP_PASSWORD"), os.Getenv("APGIC_SMTP_FROM")),
		ClientPersonal:              storage,
		AccountDeletionIntake:       storage,
		DeletionMFAKey:              deletionMFAKey,
		ModerationMFAKey:            moderationMFAKey,
		LaunchConfig: launchconfig.Config{
			JurisdictionMatrixVersion: os.Getenv("APGIC_JURISDICTION_MATRIX_VERSION"),
			RetentionPolicyVersion:    os.Getenv("APGIC_RETENTION_POLICY_VERSION"),
			SLOPolicyVersion:          os.Getenv("APGIC_SLO_POLICY_VERSION"),
			ProviderMatrixVersion:     os.Getenv("APGIC_PROVIDER_MATRIX_VERSION"),
		},
	})

	addr := envOr("APGIC_HTTP_ADDR", ":8080")
	server := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("APGIC API listening on %s", listener.Addr())
	log.Fatal(server.Serve(listener))
}

type providerWebhookKeyResolver map[string]ed25519.PublicKey

func (r providerWebhookKeyResolver) ResolveWebhookPublicKey(connectorInstanceID, keyID string) (ed25519.PublicKey, bool) {
	key, ok := r[strings.TrimSpace(connectorInstanceID)+"/"+strings.TrimSpace(keyID)]
	return key, ok
}

func consentPoliciesFromEnvironment(environment string) (map[string]privacy.ConsentPolicy, error) {
	version := strings.TrimSpace(os.Getenv("APGIC_GROWTH_CONSENT_POLICY_VERSION"))
	textVersion := strings.TrimSpace(os.Getenv("APGIC_GROWTH_CONSENT_TEXT_HASH_OR_VERSION"))
	// Explicit staging-only opt-out: keep growth consent unavailable until
	// an approved, versioned user-facing policy is deployed.
	if environment == "STAGING" && version == "DISABLED" && textVersion == "DISABLED" {
		return nil, nil
	}
	if version == "DISABLED" || textVersion == "DISABLED" {
		return nil, fmt.Errorf("growth consent DISABLED is permitted only as a complete staging-only configuration")
	}
	if version == "" && textVersion == "" {
		if runtimepostgres.RequiresDatabase(environment) {
			return nil, fmt.Errorf("growth consent policy is required in %s", environment)
		}
		return nil, nil
	}
	if version == "" || textVersion == "" || version == "CONFIG_REQUIRED" || textVersion == "CONFIG_REQUIRED" {
		return nil, fmt.Errorf("growth consent policy configuration is incomplete")
	}
	policy, err := privacy.NewConsentPolicy(privacy.PurposeGrowthSessionProjection, version, textVersion)
	if err != nil {
		return nil, err
	}
	return map[string]privacy.ConsentPolicy{policy.Purpose: policy}, nil
}

func providerWebhookKeysFromEnvironment() (connector.WebhookPublicKeyResolver, error) {
	raw := strings.TrimSpace(os.Getenv("APGIC_PROVIDER_WEBHOOK_PUBLIC_KEYS_JSON"))
	if raw == "" {
		return nil, nil
	}
	var configured map[string]map[string]string
	if err := json.Unmarshal([]byte(raw), &configured); err != nil {
		return nil, fmt.Errorf("decode APGIC_PROVIDER_WEBHOOK_PUBLIC_KEYS_JSON: %w", err)
	}
	resolver := providerWebhookKeyResolver{}
	for connectorID, keys := range configured {
		connectorID = strings.TrimSpace(connectorID)
		if connectorID == "" || len(keys) == 0 {
			return nil, fmt.Errorf("provider webhook connector id/key set must not be empty")
		}
		for keyID, encoded := range keys {
			keyID = strings.TrimSpace(keyID)
			if keyID == "" {
				return nil, fmt.Errorf("provider webhook key id must not be empty")
			}
			decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
			if err != nil || len(decoded) != ed25519.PublicKeySize {
				return nil, fmt.Errorf("provider webhook public key %s/%s must be base64 Ed25519 public key", connectorID, keyID)
			}
			resolver[connectorID+"/"+keyID] = append(ed25519.PublicKey(nil), decoded...)
		}
	}
	if len(resolver) == 0 {
		return nil, fmt.Errorf("provider webhook public-key set must not be empty")
	}
	return resolver, nil
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func clientCompatibilityPoliciesFromEnvironment(environment string) (map[clientcompat.Platform]clientcompat.Policy, error) {
	policyVersion := strings.TrimSpace(os.Getenv("APGIC_MOBILE_POLICY_VERSION"))
	contractVersion := strings.TrimSpace(os.Getenv("APGIC_MOBILE_CONTRACT_VERSION"))
	supportedContractsRaw := strings.TrimSpace(os.Getenv("APGIC_MOBILE_SUPPORTED_CONTRACTS"))
	forcedReasonRaw := strings.TrimSpace(os.Getenv("APGIC_MOBILE_FORCED_UPDATE_REASON"))

	values := []string{
		policyVersion,
		contractVersion,
		supportedContractsRaw,
		forcedReasonRaw,
		strings.TrimSpace(os.Getenv("APGIC_IOS_MIN_VERSION")),
		strings.TrimSpace(os.Getenv("APGIC_IOS_RECOMMENDED_VERSION")),
		strings.TrimSpace(os.Getenv("APGIC_IOS_MIN_BUILD")),
		strings.TrimSpace(os.Getenv("APGIC_IOS_UPDATE_URL")),
		strings.TrimSpace(os.Getenv("APGIC_ANDROID_MIN_VERSION")),
		strings.TrimSpace(os.Getenv("APGIC_ANDROID_RECOMMENDED_VERSION")),
		strings.TrimSpace(os.Getenv("APGIC_ANDROID_MIN_BUILD")),
		strings.TrimSpace(os.Getenv("APGIC_ANDROID_UPDATE_URL")),
	}
	anyConfigured := false
	for _, value := range values {
		if value != "" {
			anyConfigured = true
			break
		}
	}
	if !anyConfigured {
		if runtimepostgres.RequiresDatabase(environment) {
			return nil, fmt.Errorf("versioned mobile compatibility policy is required in %s", environment)
		}
		return nil, nil
	}
	for _, value := range values {
		if value == "" {
			return nil, fmt.Errorf("mobile compatibility policy is incomplete")
		}
	}

	supportedContracts := splitCSV(supportedContractsRaw)
	if len(supportedContracts) == 0 {
		return nil, fmt.Errorf("supported contract versions are required")
	}
	forcedReason := clientcompat.ForcedUpdateReason(forcedReasonRaw)
	switch forcedReason {
	case clientcompat.SecurityCritical, clientcompat.LegalCritical, clientcompat.IncompatibleCritical:
	default:
		return nil, fmt.Errorf("unsupported forced-update reason %q", forcedReasonRaw)
	}

	buildPolicy := func(platform clientcompat.Platform, prefix string) (clientcompat.Policy, error) {
		minimum, err := clientcompat.ParseVersion(os.Getenv(prefix + "_MIN_VERSION"))
		if err != nil {
			return clientcompat.Policy{}, fmt.Errorf("%s minimum version: %w", platform, err)
		}
		recommended, err := clientcompat.ParseVersion(os.Getenv(prefix + "_RECOMMENDED_VERSION"))
		if err != nil {
			return clientcompat.Policy{}, fmt.Errorf("%s recommended version: %w", platform, err)
		}
		minimumBuild, err := strconv.Atoi(strings.TrimSpace(os.Getenv(prefix + "_MIN_BUILD")))
		if err != nil || minimumBuild <= 0 {
			return clientcompat.Policy{}, fmt.Errorf("%s minimum build must be a positive integer", platform)
		}
		policy := clientcompat.Policy{
			Platform:                  platform,
			MinimumSupported:          minimum,
			Recommended:               recommended,
			MinimumBuild:              minimumBuild,
			ContractVersion:           contractVersion,
			SupportedContractVersions: supportedContracts,
			PolicyVersion:             policyVersion,
			MinimumUpdateReason:       forcedReason,
			UpdateURL:                 strings.TrimSpace(os.Getenv(prefix + "_UPDATE_URL")),
		}
		if _, err := clientcompat.EvaluateClient(recommended, minimumBuild, contractVersion, policy); err != nil {
			return clientcompat.Policy{}, fmt.Errorf("%s policy: %w", platform, err)
		}
		return policy, nil
	}

	ios, err := buildPolicy(clientcompat.IOS, "APGIC_IOS")
	if err != nil {
		return nil, err
	}
	android, err := buildPolicy(clientcompat.Android, "APGIC_ANDROID")
	if err != nil {
		return nil, err
	}
	return map[clientcompat.Platform]clientcompat.Policy{
		clientcompat.IOS:     ios,
		clientcompat.Android: android,
	}, nil
}

func splitCSV(raw string) []string {
	seen := make(map[string]struct{})
	values := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		value := strings.TrimSpace(part)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		values = append(values, value)
	}
	return values
}

func remoteConfigProviderFromEnvironment(environment string) (func(time.Time) (remoteconfig.SignedEnvelope, error), error) {
	keyID := strings.TrimSpace(os.Getenv("APGIC_REMOTE_CONFIG_KEY_ID"))
	privateKeyRaw := strings.TrimSpace(os.Getenv("APGIC_REMOTE_CONFIG_PRIVATE_KEY_BASE64"))
	versionRaw := strings.TrimSpace(os.Getenv("APGIC_REMOTE_CONFIG_VERSION"))
	policyID := strings.TrimSpace(os.Getenv("APGIC_REMOTE_CONFIG_POLICY_ID"))
	ttlRaw := strings.TrimSpace(os.Getenv("APGIC_REMOTE_CONFIG_TTL_SECONDS"))
	disabledRaw := strings.TrimSpace(os.Getenv("APGIC_REMOTE_CONFIG_DISABLED_CAPABILITIES"))

	values := []string{keyID, privateKeyRaw, versionRaw, policyID, ttlRaw}
	anyConfigured := false
	for _, value := range values {
		if value != "" {
			anyConfigured = true
			break
		}
	}
	if !anyConfigured {
		if runtimepostgres.RequiresDatabase(environment) {
			return nil, fmt.Errorf("signed remote config is required in %s", environment)
		}
		return nil, nil
	}
	for _, value := range values {
		if value == "" {
			return nil, fmt.Errorf("remote config is incomplete")
		}
	}

	privateKeyBytes, err := base64.StdEncoding.DecodeString(privateKeyRaw)
	if err != nil {
		return nil, fmt.Errorf("remote config private key must be valid base64")
	}
	var privateKey ed25519.PrivateKey
	switch len(privateKeyBytes) {
	case ed25519.SeedSize:
		privateKey = ed25519.NewKeyFromSeed(privateKeyBytes)
	case ed25519.PrivateKeySize:
		privateKey = ed25519.PrivateKey(privateKeyBytes)
	default:
		return nil, fmt.Errorf("remote config private key must decode to 32-byte seed or 64-byte Ed25519 private key")
	}
	version, err := strconv.ParseUint(versionRaw, 10, 64)
	if err != nil || version == 0 {
		return nil, fmt.Errorf("remote config version must be a positive integer")
	}
	ttlSeconds, err := strconv.Atoi(ttlRaw)
	if err != nil || ttlSeconds < 60 || ttlSeconds > 604800 {
		return nil, fmt.Errorf("remote config TTL must be between 60 and 604800 seconds")
	}

	disabled := make([]remoteconfig.Capability, 0)
	reasons := make(map[remoteconfig.Capability]string)
	for _, item := range splitCSV(disabledRaw) {
		parts := strings.SplitN(item, ":", 2)
		capability := remoteconfig.Capability(strings.TrimSpace(parts[0]))
		disabled = append(disabled, capability)
		if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			reasons[capability] = strings.TrimSpace(parts[1])
		}
	}
	publisher, err := remoteconfig.NewPublisher(
		keyID,
		privateKey,
		version,
		policyID,
		time.Duration(ttlSeconds)*time.Second,
		disabled,
		reasons,
	)
	if err != nil {
		return nil, err
	}
	return publisher.Envelope, nil
}

// financeStore keeps a nil *Checker from becoming a non-nil interface, so the
// finance endpoints fail closed (503) when no database is configured.
func financeStore(storage *runtimepostgres.Checker) httpapi.FinanceStore {
	if storage == nil {
		return nil
	}
	return storage
}

func financeMFAStore(storage *runtimepostgres.Checker) httpapi.FinanceMFAStore {
	if storage == nil {
		return nil
	}
	return storage
}

func financeOperationsStore(storage *runtimepostgres.Checker) httpapi.FinanceOperationsStore {
	if storage == nil {
		return nil
	}
	return storage
}
