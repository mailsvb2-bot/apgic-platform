package ucr

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math"
	"net/url"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/communication"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

// ConsultationIssuer reuses the established UCR transport, without allowing
// group-event registration to authorize one-to-one consultations.
func (c *Client) ConsultationIssuer(providerID string) (communication.RoomIssuer, error) {
	if c == nil || providerID == "" || c.providerID != providerID {
		return nil, communication.ErrRoomIssuerUnavailable
	}
	return consultationIssuer{client: c}, nil
}

type consultationIssuer struct{ client *Client }

const consultationGrantTTL = 30 // fixed per retry; UCR hashes the request

func (i consultationIssuer) IssueRoomJoin(ctx context.Context, req communication.CredentialRequest) (communication.IssuedRoomGrant, error) {
	c := i.client
	binding := req.RoomContext
	if c == nil || req.ProviderInstanceID != c.providerID || req.Scope != "ROOM_JOIN" ||
		strings.TrimSpace(req.BookingID) == "" || strings.TrimSpace(req.IdempotencyKey) == "" ||
		!binding.ValidFor(req.IdentityID, req.Role) || req.ExpiresAt.IsZero() ||
		c.now().Before(binding.OpensAt) || !c.now().Before(binding.ClosesAt) ||
		req.ExpiresAt.After(binding.ClosesAt) {
		return communication.IssuedRoomGrant{}, communication.ErrRoomGrantInvalid
	}
	early := binding.StartsAt.Sub(binding.OpensAt) / time.Second
	late := binding.ClosesAt.Sub(binding.EndsAt) / time.Second
	if early < 0 || late < 0 || early > 31_536_000 || late > 31_536_000 ||
		!binding.OpensAt.Add(early*time.Second).Equal(binding.StartsAt) ||
		!binding.EndsAt.Add(late*time.Second).Equal(binding.ClosesAt) {
		return communication.IssuedRoomGrant{}, communication.ErrRoomGrantInvalid
	}
	if err := c.capabilities(ctx, binding.TenantScope, 1, liveevents.Group); err != nil {
		return communication.IssuedRoomGrant{}, communication.ErrRoomIssuerUnavailable
	}
	// UCR owns the durable external conference identity and deduplication.
	// The booking namespace never overlaps public events. If canonical
	// booking participants or schedule change, reject the old provider room.
	externalID := "apgic-r3:" + req.BookingID
	encodedRoom := base64.StdEncoding.EncodeToString([]byte(externalID))
	// Hash both intended principals into the provider-owned room descriptor.
	// Reusing the booking id after a participant change must never admit a
	// newly booked party to an old room which still contains a former party.
	bindingEncoded, err := consultationBindingEncoded(req)
	if err != nil {
		return communication.IssuedRoomGrant{}, err
	}
	schedule := map[string]any{
		"starts_at_unix_ms":   binding.StartsAt.UnixMilli(),
		"planned_end_unix_ms": binding.EndsAt.UnixMilli(),
		"join_before_seconds": int64(early),
		"join_after_seconds":  int64(late),
	}
	response, err := c.request(ctx, "POST", "/v1/conferences", map[string]any{
		"scope": c.scope(binding.TenantScope), "integration_id": c.integrationID,
		"external_conference_id_b64": encodedRoom,
		"idempotency_key":            "apgic-r3-conference-" + req.BookingID,
		"mode":                       "meeting", "schedule": schedule,
		"metadata": []map[string]string{{"key": "apgic_r3_booking_binding", "value_b64": bindingEncoded}},
	})
	if err != nil {
		return communication.IssuedRoomGrant{}, communication.ErrRoomIssuerUnavailable
	}
	createdID := str(child(response, "conference"), "conference_id")
	// An idempotent create receipt may describe the initial state. Read the
	// current canonical provider room instead of using a stale receipt.
	resolved, err := c.request(ctx, "POST", "/v1/conferences/resolve", map[string]any{
		"scope": c.scope(binding.TenantScope), "integration_id": c.integrationID,
		"external_conference_id_b64": encodedRoom,
	})
	if err != nil {
		return communication.IssuedRoomGrant{}, communication.ErrRoomIssuerUnavailable
	}
	conf := child(resolved, "conference")
	scheduleRef := child(conf, "schedule")
	conferenceID := str(conf, "conference_id")
	lifecycle := str(conf, "lifecycle")
	if !validOpaqueRef(conferenceID) || conferenceID != createdID || !exactBindingMetadata(conf, bindingEncoded) || str(child(conf, "scope"), "tenant_id") != binding.TenantScope || child(conf, "scope")["namespace_id"] != nil ||
		str(conf, "integration_id") != c.integrationID || str(conf, "external_conference_id_b64") != encodedRoom ||
		str(conf, "mode") != "meeting" ||
		!exactNumber(scheduleRef, "starts_at_unix_ms", float64(binding.StartsAt.UnixMilli())) ||
		!exactNumber(scheduleRef, "planned_end_unix_ms", float64(binding.EndsAt.UnixMilli())) ||
		!exactNumber(scheduleRef, "join_before_seconds", float64(early)) ||
		!exactNumber(scheduleRef, "join_after_seconds", float64(late)) ||
		(lifecycle != "scheduled" && lifecycle != "waiting" && lifecycle != "live") {
		return communication.IssuedRoomGrant{}, communication.ErrRoomGrantConflict
	}
	room := liveevents.MediaRoom{EventID: externalID, OrganizationID: binding.TenantScope,
		ProviderInstanceID: c.providerID, ConferenceID: conferenceID, IntegrationID: c.integrationID,
		StartsAt: binding.StartsAt, EndsAt: binding.EndsAt, Capacity: 1, Format: liveevents.Group}
	// Enrollment provisions the two booked provider identities only; each
	// still requires its own separate, authorized APGIC grant request.
	if err := c.enrollScoped(ctx, room, binding.SpecialistIdentityID, "owner", "apgic-r3", true); err != nil {
		return communication.IssuedRoomGrant{}, communication.ErrRoomIssuerUnavailable
	}
	if err := c.enrollScoped(ctx, room, binding.ClientIdentityID, "attendee", "apgic-r3", true); err != nil {
		return communication.IssuedRoomGrant{}, communication.ErrRoomIssuerUnavailable
	}
	runtime, err := c.prepareRuntime(ctx, room)
	if err != nil || !yes(runtime, "group_ready") || !yes(runtime, "call_ready") || !exactNumber(runtime, "admitted_participant_count", 2) {
		return communication.IssuedRoomGrant{}, communication.ErrRoomIssuerUnavailable
	}
	if lifecycle == "scheduled" {
		transition := c.context(room)
		transition["target"] = "waiting"
		transition["idempotency_key"] = "apgic-r3-waiting-" + req.BookingID
		result, err := c.request(ctx, "POST", "/v1/conferences/lifecycle", transition)
		if err != nil || str(child(result, "conference"), "lifecycle") != "waiting" {
			return communication.IssuedRoomGrant{}, communication.ErrRoomIssuerUnavailable
		}
	}
	if !yes(conf, "entry_open") {
		// Never reopen an intentionally closed live conference.
		if lifecycle == "live" {
			return communication.IssuedRoomGrant{}, communication.ErrRoomGrantConflict
		}
		entry := c.context(room)
		entry["entry_open"] = true
		entry["idempotency_key"] = "apgic-r3-entry-" + req.BookingID
		result, err := c.request(ctx, "POST", "/v1/conferences/entry", entry)
		if err != nil || !yes(child(result, "conference"), "entry_open") {
			return communication.IssuedRoomGrant{}, communication.ErrRoomIssuerUnavailable
		}
	}
	// An idempotency replay can return a historic entry-open response.
	// Re-read current provider-owned state and binding before issuing a grant.
	latest, err := c.request(ctx, "POST", "/v1/conferences/resolve", map[string]any{
		"scope": c.scope(binding.TenantScope), "integration_id": c.integrationID,
		"external_conference_id_b64": encodedRoom,
	})
	finalRoom := child(latest, "conference")
	finalLifecycle := str(finalRoom, "lifecycle")
	if err != nil || str(finalRoom, "conference_id") != conferenceID ||
		str(child(finalRoom, "scope"), "tenant_id") != binding.TenantScope ||
		child(finalRoom, "scope")["namespace_id"] != nil ||
		str(finalRoom, "integration_id") != c.integrationID ||
		str(finalRoom, "external_conference_id_b64") != encodedRoom ||
		!exactBindingMetadata(finalRoom, bindingEncoded) || !yes(finalRoom, "entry_open") ||
		(finalLifecycle != "waiting" && finalLifecycle != "live") {
		return communication.IssuedRoomGrant{}, communication.ErrRoomGrantConflict
	}
	// Reject a late/short lease rather than issue overlong credentials or
	// change the fixed TTL on the same canonical idempotency key.
	if req.ExpiresAt.Sub(c.now()) < consultationGrantTTL*time.Second {
		return communication.IssuedRoomGrant{}, communication.ErrRoomGrantInvalid
	}
	grantRequest := c.context(room)
	grantRequest["external_user_id_b64"] = base64.StdEncoding.EncodeToString([]byte(req.IdentityID))
	grantRequest["ttl_seconds"] = consultationGrantTTL
	grantRequest["use_policy"] = "single_use"
	grantRequest["idempotency_key"] = "apgic-r3-grant-" + req.IdempotencyKey
	result, err := c.request(ctx, "POST", "/v1/join-grants", grantRequest)
	if err != nil {
		return communication.IssuedRoomGrant{}, communication.ErrRoomIssuerUnavailable
	}
	grant := child(result, "grant")
	reference := str(grant, "session_id")
	joinURL, err := url.Parse(str(grant, "join_url"))
	rawExpiry := num(grant, "expires_at_unix_ms")
	if err != nil || joinURL.User != nil || joinURL.Scheme != "https" ||
		joinURL.Scheme+"://"+joinURL.Host != c.joinOrigin || joinURL.RawQuery != "" ||
		!validOpaqueRef(reference) || rawExpiry <= 0 || rawExpiry > 9_007_199_254_740_991 || math.Trunc(rawExpiry) != rawExpiry {
		return communication.IssuedRoomGrant{}, communication.ErrRoomGrantInvalid
	}
	expiry := time.UnixMilli(int64(rawExpiry)).UTC()
	values, err := url.ParseQuery(joinURL.Fragment)
	if err != nil || len(values["ucr_join"]) != 1 || values.Get("ucr_join") == "" ||
		!expiry.After(c.now()) || expiry.After(req.ExpiresAt) ||
		expiry.After(c.now().Add(consultationGrantTTL*time.Second)) {
		return communication.IssuedRoomGrant{}, communication.ErrRoomGrantInvalid
	}
	return communication.IssuedRoomGrant{ProviderRoomRef: conferenceID, ProviderCredentialRef: reference, JoinURI: joinURL.String(), ExpiresAt: expiry}, nil
}

// ActivateRoomAdmission is deliberately separate from issuing a credential.
// UCR waiting rooms do not admit realtime media. Only the canonical booked
// specialist, after durable APGIC authorization, may open this exact room.
func (i consultationIssuer) ActivateRoomAdmission(ctx context.Context, req communication.CredentialRequest, grant communication.IssuedRoomGrant) error {
	c := i.client
	binding := req.RoomContext
	if c == nil || req.ProviderInstanceID != c.providerID || req.Role != communication.RoleSpecialist ||
		req.Scope != "ROOM_JOIN" || !binding.ValidFor(req.IdentityID, req.Role) || !validOpaqueRef(grant.ProviderRoomRef) ||
		!validOpaqueRef(grant.ProviderCredentialRef) || !grant.ExpiresAt.After(c.now()) || grant.ExpiresAt.After(req.ExpiresAt) ||
		c.now().Before(binding.OpensAt) || !c.now().Before(binding.ClosesAt) {
		return communication.ErrRoomGrantInvalid
	}
	encoded, err := consultationBindingEncoded(req)
	if err != nil {
		return err
	}
	external := base64.StdEncoding.EncodeToString([]byte("apgic-r3:" + req.BookingID))
	room := liveevents.MediaRoom{OrganizationID: binding.TenantScope, IntegrationID: c.integrationID, ConferenceID: grant.ProviderRoomRef}
	resolve := func() (string, error) {
		result, err := c.request(ctx, "POST", "/v1/conferences/resolve", map[string]any{
			"scope": c.scope(binding.TenantScope), "integration_id": c.integrationID, "external_conference_id_b64": external,
		})
		conf := child(result, "conference")
		state := str(conf, "lifecycle")
		schedule := child(conf, "schedule")
		if err != nil || str(conf, "conference_id") != grant.ProviderRoomRef || str(conf, "integration_id") != c.integrationID ||
			str(child(conf, "scope"), "tenant_id") != binding.TenantScope || child(conf, "scope")["namespace_id"] != nil ||
			str(conf, "external_conference_id_b64") != external || !exactBindingMetadata(conf, encoded) ||
			str(conf, "mode") != "meeting" || !exactNumber(schedule, "starts_at_unix_ms", float64(binding.StartsAt.UnixMilli())) ||
			!exactNumber(schedule, "planned_end_unix_ms", float64(binding.EndsAt.UnixMilli())) ||
			!exactNumber(schedule, "join_before_seconds", binding.StartsAt.Sub(binding.OpensAt).Seconds()) ||
			!exactNumber(schedule, "join_after_seconds", binding.ClosesAt.Sub(binding.EndsAt).Seconds()) ||
			!yes(conf, "entry_open") || (state != "waiting" && state != "live") {
			return "", communication.ErrRoomGrantConflict
		}
		return state, nil
	}
	state, err := resolve()
	if err != nil {
		return err
	}
	if !grant.ExpiresAt.After(c.now()) || !c.now().Before(binding.ClosesAt) {
		return communication.ErrRoomGrantInvalid
	}
	if state == "live" {
		return nil
	}
	transition := c.context(room)
	transition["target"] = "live"
	transition["idempotency_key"] = "apgic-r3-admission-" + req.BookingID
	_, err = c.request(ctx, "POST", "/v1/conferences/lifecycle", transition)
	if err != nil {
		return communication.ErrRoomIssuerUnavailable
	}
	// A successful idempotent reply may be historical. Only current live
	// provider state admits the specialist to the actual encrypted media path.
	state, err = resolve()
	if err != nil || state != "live" || !grant.ExpiresAt.After(c.now()) || !c.now().Before(binding.ClosesAt) {
		return communication.ErrRoomGrantConflict
	}
	return nil
}

func consultationBindingEncoded(req communication.CredentialRequest) (string, error) {
	binding := req.RoomContext
	bindingBytes, err := json.Marshal([]any{"apgic-r3-binding-v1", req.BookingID, binding.TenantScope,
		binding.ClientIdentityID, binding.SpecialistIdentityID, binding.StartsAt.UnixMilli(),
		binding.EndsAt.UnixMilli(), binding.OpensAt.UnixMilli(), binding.ClosesAt.UnixMilli()})
	if err != nil {
		return "", communication.ErrRoomGrantInvalid
	}
	bindingHash := sha256.Sum256(bindingBytes)
	return base64.StdEncoding.EncodeToString(bindingHash[:]), nil
}

func validOpaqueRef(value string) bool {
	if len(value) < 1 || len(value) > 128 {
		return false
	}
	for _, ch := range value {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}

func exactNumber(row map[string]any, key string, expected float64) bool {
	value, ok := row[key].(float64)
	return ok && value == expected
}

func exactBindingMetadata(conf map[string]any, expected string) bool {
	rows, ok := conf["metadata"].([]any)
	if !ok {
		return false
	}
	matches := 0
	for _, row := range rows {
		metadata, ok := row.(map[string]any)
		if !ok {
			return false
		}
		if str(metadata, "key") == "apgic_r3_booking_binding" {
			if str(metadata, "value_b64") != expected {
				return false
			}
			matches++
		}
	}
	return matches == 1
}
