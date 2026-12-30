package ucr

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

// Client calls the existing UCR Universal Conference API via a machine
// principal. Credentials and media grant signatures stay owned by UCR.
type Client struct {
	endpoint      *url.URL
	joinOrigin    string
	integrationID string
	providerID    string
	bearer        string
	httpClient    *http.Client
	now           func() time.Time
}

func NewFromEnvironment() (*Client, error) {
	endpoint := strings.TrimSpace(os.Getenv("APGIC_UCR_CONFERENCE_URL"))
	bearer := strings.TrimSpace(os.Getenv("APGIC_UCR_MACHINE_BEARER"))
	integration := strings.TrimSpace(os.Getenv("APGIC_UCR_INTEGRATION_ID"))
	provider := strings.TrimSpace(os.Getenv("APGIC_UCR_CONNECTOR_INSTANCE_ID"))
	joinOrigin := strings.TrimSpace(os.Getenv("APGIC_UCR_JOIN_ORIGIN"))
	if endpoint == "" && bearer == "" && integration == "" && provider == "" && joinOrigin == "" {
		return nil, nil
	}
	return NewClient(endpoint, bearer, integration, provider, joinOrigin, &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, time.Now)
}
func NewClient(endpoint, bearer, integration, provider, joinOrigin string, client *http.Client, now func() time.Time) (*Client, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"))) {
		return nil, liveevents.ErrInvalid
	}
	j, err := url.Parse(joinOrigin)
	if err != nil || j.Host == "" || j.Scheme != "https" || j.User != nil || j.Path != "" || j.RawQuery != "" || j.Fragment != "" ||
		strings.TrimSpace(bearer) == "" || len(bearer) > 8192 || strings.ContainsAny(bearer, " \r\t\n") ||
		strings.TrimSpace(integration) == "" || strings.TrimSpace(provider) == "" || client == nil || now == nil {
		return nil, liveevents.ErrInvalid
	}
	return &Client{endpoint: u, joinOrigin: j.Scheme + "://" + j.Host, integrationID: integration, providerID: provider, bearer: bearer, httpClient: client, now: now}, nil
}

// Every UCR response uses the same bounded, lossless JSON boundary.
func (c *Client) request(ctx context.Context, method, path string, payload any) (map[string]any, error) {
	var reader io.Reader
	if payload != nil {
		bytes, err := json.Marshal(payload)
		if err != nil {
			return nil, liveevents.ErrInvalid
		}
		reader = bytespkg(bytes)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	endpoint := *c.endpoint
	endpoint.Path = path
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), reader)
	if err != nil {
		return nil, liveevents.ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.bearer)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, liveevents.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		return nil, liveevents.ErrUnavailable
	}
	return decodeProviderResponse(resp.Body)
}

func decodeProviderResponse(reader io.Reader) (map[string]any, error) {
	body, err := io.ReadAll(io.LimitReader(reader, 64*1024+1))
	if err != nil || len(body) > 64*1024 {
		return nil, liveevents.ErrUnavailable
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	value, err := decodeUniqueProviderValue(dec, 0)
	out, ok := value.(map[string]any)
	if err != nil || !ok || out == nil {
		return nil, liveevents.ErrUnavailable
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, liveevents.ErrUnavailable
	}
	return out, nil
}

// Decoding directly to a map silently discards earlier duplicate fields.
// Preserve the exact provider response contract at every nesting level,
// including escaped spellings of the same key, without changing numbers.
func decodeUniqueProviderValue(dec *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, liveevents.ErrUnavailable
	}
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return token, nil
	}
	switch delim {
	case '{':
		obj := make(map[string]any)
		for dec.More() {
			rawKey, err := dec.Token()
			key, ok := rawKey.(string)
			if err != nil || !ok {
				return nil, liveevents.ErrUnavailable
			}
			if _, exists := obj[key]; exists {
				return nil, liveevents.ErrUnavailable
			}
			v, err := decodeUniqueProviderValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			obj[key] = v
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim('}') {
			return nil, liveevents.ErrUnavailable
		}
		return obj, nil
	case '[':
		array := make([]any, 0)
		for dec.More() {
			v, err := decodeUniqueProviderValue(dec, depth+1)
			if err != nil {
				return nil, err
			}
			array = append(array, v)
		}
		end, err := dec.Token()
		if err != nil || end != json.Delim(']') {
			return nil, liveevents.ErrUnavailable
		}
		return array, nil
	default:
		return nil, liveevents.ErrUnavailable
	}
}

func bytespkg(b []byte) io.Reader { return bytes.NewReader(b) }
func child(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	return v
}
func str(m map[string]any, key string) string        { v, _ := m[key].(string); return v }
func yes(m map[string]any, key string) bool          { v, _ := m[key].(bool); return v }
func (c *Client) scope(org string) map[string]string { return map[string]string{"tenant_id": org} }

// A room belongs to the configured UCR connector and integration, never
// to arbitrary coordinates supplied by a caller or provider response.
func (c *Client) ownsRoom(room liveevents.MediaRoom) bool {
	return c != nil && room.ProviderInstanceID == c.providerID && room.IntegrationID == c.integrationID &&
		validOpaqueRef(room.OrganizationID) && validOpaqueRef(room.ConferenceID)
}
func (c *Client) context(room liveevents.MediaRoom) map[string]any {
	return map[string]any{"scope": c.scope(room.OrganizationID), "integration_id": room.IntegrationID, "conference_id": room.ConferenceID}
}
func (c *Client) capabilities(ctx context.Context, org string, capacity int, format liveevents.Format) error {
	target := *c.endpoint
	target.Path = "/v1/capabilities"
	target.RawQuery = url.Values{"tenant_id": {org}, "integration_id": {c.integrationID}}.Encode()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", target.String(), nil)
	if err != nil {
		return liveevents.ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.bearer)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return liveevents.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return liveevents.ErrUnavailable
	}
	result, err := decodeProviderResponse(resp.Body)
	if err != nil {
		return err
	}
	caps := child(result, "capabilities")
	maxParticipants, exact := providerInteger(caps, "max_participants", 2_147_483_647)
	if !exact || capacity < 1 || int64(capacity) >= maxParticipants ||
		!yes(caps, "browser_realtime_gateway") || !yes(caps, "production_webrtc") || !yes(caps, "turn") || !yes(caps, "video") ||
		((format == liveevents.Webinar || format == liveevents.Conference) && !yes(caps, "webinar")) || (capacity > 100 && !yes(caps, "horizontal_sfu")) {
		return liveevents.ErrUnavailable
	}
	return nil
}

// Prepare materializes the canonical Owner and Group in UCR. No Call
// exists before an invited attendee has a device: call_ready=false is a
// legitimate scheduled event, not evidence of a broken conference.
func (c *Client) Prepare(ctx context.Context, e liveevents.Event) (liveevents.MediaRoom, error) {
	if strings.TrimSpace(e.OrganizerIdentityID) == "" {
		return liveevents.MediaRoom{}, liveevents.ErrForbidden
	}
	if err := c.capabilities(ctx, e.OrganizationID, e.Capacity, e.Format); err != nil {
		return liveevents.MediaRoom{}, err
	}
	mode := "meeting"
	if e.Format == liveevents.Webinar || e.Format == liveevents.Conference {
		mode = "webinar"
	}
	external := base64.StdEncoding.EncodeToString([]byte(e.ID))
	result, err := c.request(ctx, "POST", "/v1/conferences", map[string]any{
		"scope": c.scope(e.OrganizationID), "integration_id": c.integrationID,
		"external_conference_id_b64": external,
		"idempotency_key":            "apgic-r9-conference-" + e.ID, "mode": mode,
		"schedule": map[string]any{"starts_at_unix_ms": e.StartsAt.UnixMilli(),
			"planned_end_unix_ms": e.EndsAt.UnixMilli(), "join_before_seconds": 900,
			"join_after_seconds": 900},
	})
	if err != nil {
		return liveevents.MediaRoom{}, err
	}
	conference := child(result, "conference")
	id := str(conference, "conference_id")
	schedule := child(conference, "schedule")
	if !validOpaqueRef(id) || str(child(conference, "scope"), "tenant_id") != e.OrganizationID ||
		child(conference, "scope")["namespace_id"] != nil || str(conference, "integration_id") != c.integrationID ||
		str(conference, "external_conference_id_b64") != external || str(conference, "mode") != mode ||
		!exactNumber(schedule, "starts_at_unix_ms", e.StartsAt.UnixMilli()) ||
		!exactNumber(schedule, "planned_end_unix_ms", e.EndsAt.UnixMilli()) ||
		!exactNumber(schedule, "join_before_seconds", 900) || !exactNumber(schedule, "join_after_seconds", 900) ||
		(str(conference, "lifecycle") != "scheduled" && str(conference, "lifecycle") != "waiting" &&
			!(e.State == liveevents.Live && str(conference, "lifecycle") == "live")) {
		return liveevents.MediaRoom{}, liveevents.ErrUnavailable
	}
	room := liveevents.MediaRoom{EventID: e.ID, OrganizationID: e.OrganizationID,
		ProviderInstanceID: c.providerID, ConferenceID: id, IntegrationID: c.integrationID,
		ProviderReadyAt: c.now().UTC(), StartsAt: e.StartsAt, EndsAt: e.EndsAt,
		Capacity: e.Capacity, Format: e.Format, State: e.State}
	if err := c.Enroll(ctx, room, e.OrganizerIdentityID, "owner"); err != nil {
		return liveevents.MediaRoom{}, err
	}
	ready, err := c.prepareRuntime(ctx, room)
	if err != nil || !yes(ready, "group_ready") {
		return liveevents.MediaRoom{}, liveevents.ErrUnavailable
	}
	// A real Call is built later, once the owner and an attendee have
	// device-ready UCR profiles. Never claim a live Call at publication.
	return room, nil
}
func (c *Client) prepareRuntime(ctx context.Context, room liveevents.MediaRoom) (map[string]any, error) {
	if !c.ownsRoom(room) {
		return nil, liveevents.ErrUnavailable
	}
	payload := c.context(room)
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, liveevents.ErrUnavailable
	}
	payload["idempotency_key"] = "apgic-r9-runtime-" + room.EventID + "-" + hex.EncodeToString(nonce)
	response, err := c.request(ctx, "POST", "/v1/conferences/runtime", payload)
	if err != nil {
		return nil, err
	}
	runtime := child(response, "runtime")
	if runtime == nil {
		return nil, liveevents.ErrUnavailable
	}
	return runtime, nil
}
func (c *Client) Change(ctx context.Context, room liveevents.MediaRoom, target liveevents.State) error {
	if !c.ownsRoom(room) {
		return liveevents.ErrUnavailable
	}
	if err := c.capabilities(ctx, room.OrganizationID, room.Capacity, room.Format); err != nil {
		return err
	}
	steps := []string{}
	switch target {
	case liveevents.Published:
		steps = []string{"waiting"}
	case liveevents.Live:
		steps = []string{"live"}
	case liveevents.Completed, liveevents.Cancelled:
		steps = []string{"ending", "ended"}
	default:
		return liveevents.ErrInvalid
	}
	for _, step := range steps {
		payload := c.context(room)
		payload["target"] = step
		payload["idempotency_key"] = "apgic-r9-state-" + room.EventID + "-" + step
		result, err := c.request(ctx, "POST", "/v1/conferences/lifecycle", payload)
		if err != nil {
			return err
		}
		if str(child(result, "conference"), "lifecycle") != step {
			return liveevents.ErrUnavailable
		}
	}
	if target == liveevents.Published {
		payload := c.context(room)
		payload["entry_open"] = true
		payload["idempotency_key"] = "apgic-r9-entry-" + room.EventID
		result, err := c.request(ctx, "POST", "/v1/conferences/entry", payload)
		if err != nil {
			return err
		}
		if !yes(child(result, "conference"), "entry_open") {
			return liveevents.ErrUnavailable
		}
	}
	return nil
}

// Enroll synchronizes provider participants/devices, with a single stable
// owner identity. It never issues a join grant and cannot bypass APGIC's SQL
// authorization; callers must first prove registration/owner eligibility.
func (c *Client) Enroll(ctx context.Context, room liveevents.MediaRoom, identity, role string) error {
	return c.enrollScoped(ctx, room, identity, role, "apgic-r9", false)
}

func (c *Client) enrollScoped(ctx context.Context, room liveevents.MediaRoom, identity, role, namespace string, strict bool) error {
	if !c.ownsRoom(room) {
		return liveevents.ErrUnavailable
	}
	if strings.TrimSpace(identity) == "" || (role != "owner" && role != "attendee") {
		return liveevents.ErrForbidden
	}
	participant := c.context(room)
	encoded := base64.StdEncoding.EncodeToString([]byte(identity))
	participant["external_user_id_b64"] = encoded
	participant["role"] = role
	participant["idempotency_key"] = namespace + "-participant-" + room.EventID + "-" + identity
	result, err := c.request(ctx, "POST", "/v1/participants", participant)
	if err != nil {
		return err
	}
	record := child(result, "participant")
	audioMuted, muteKnown := record["audio_muted"].(bool)
	if !yes(record, "active") || str(record, "role") != role || str(record, "external_user_id_b64") != encoded ||
		(strict && (!yes(record, "publish_audio_allowed") || !yes(record, "publish_video_allowed") || !yes(record, "camera_allowed") || !muteKnown || audioMuted)) {
		return liveevents.ErrUnavailable
	}
	device := c.context(room)
	device["external_user_id_b64"] = encoded
	device["idempotency_key"] = namespace + "-device-" + room.EventID + "-" + identity
	result, err = c.request(ctx, "POST", "/v1/participant-devices", device)
	if err != nil {
		return err
	}
	if !yes(child(result, "device"), "active") || str(child(result, "device"), "external_user_id_b64") != encoded {
		return liveevents.ErrUnavailable
	}
	return nil
}
func (c *Client) Join(ctx context.Context, room liveevents.MediaRoom, identity, role string) (liveevents.MediaGrant, error) {
	if !c.ownsRoom(room) {
		return liveevents.MediaGrant{}, liveevents.ErrUnavailable
	}
	if role != "host" && role != "attendee" {
		return liveevents.MediaGrant{}, liveevents.ErrForbidden
	}
	if err := c.capabilities(ctx, room.OrganizationID, room.Capacity, room.Format); err != nil {
		return liveevents.MediaGrant{}, err
	}
	ucrRole := "attendee"
	if role == "host" {
		ucrRole = "owner"
	}
	if err := c.Enroll(ctx, room, identity, ucrRole); err != nil {
		return liveevents.MediaGrant{}, err
	}
	runtime, err := c.prepareRuntime(ctx, room)
	if err != nil || !yes(runtime, "group_ready") || !yes(runtime, "call_ready") {
		return liveevents.MediaGrant{}, liveevents.ErrUnavailable
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(identity))
	request := c.context(room)
	request["external_user_id_b64"] = encoded
	const ttl = 120
	request["ttl_seconds"] = ttl
	request["use_policy"] = "single_use"
	// UCR single-use join grants need a fresh idempotency identity for each
	// new attempt; bucket reuse can strand reconnecting participants.
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return liveevents.MediaGrant{}, liveevents.ErrUnavailable
	}
	request["idempotency_key"] = "apgic-r9-join-" + room.EventID + "-" + identity + "-" + hex.EncodeToString(nonce)
	result, err := c.request(ctx, "POST", "/v1/join-grants", request)
	if err != nil {
		return liveevents.MediaGrant{}, err
	}
	grant, _, err := c.decodeJoinGrant(child(result, "grant"), ttl*time.Second, time.Time{})
	if err != nil {
		return liveevents.MediaGrant{}, err
	}
	return grant, nil
}

// The provider owns grant publication. Both consultation and group entry
// require its exact session reference, requested TTL and fragment-only token.
func (c *Client) decodeJoinGrant(row map[string]any, ttl time.Duration, notAfter time.Time) (liveevents.MediaGrant, string, error) {
	reference := str(row, "session_id")
	u, err := url.Parse(str(row, "join_url"))
	expiryMs, exact := providerInteger(row, "expires_at_unix_ms", 9_007_199_254_740_991)
	if err != nil || u.User != nil || u.Scheme != "https" || u.Scheme+"://"+u.Host != c.joinOrigin ||
		u.RawQuery != "" || u.ForceQuery || !validOpaqueRef(reference) || !exact || expiryMs == 0 || ttl <= 0 {
		return liveevents.MediaGrant{}, "", liveevents.ErrUnavailable
	}
	fragment, err := url.ParseQuery(u.Fragment)
	token := fragment.Get("ucr_join")
	now := c.now()
	expiry := time.UnixMilli(expiryMs).UTC()
	if err != nil || len(fragment) != 1 || len(fragment["ucr_join"]) != 1 || token == "" || len(token) > 8192 ||
		strings.ContainsAny(token, " \t\r\n") || !expiry.After(now) || expiry.After(now.Add(ttl)) ||
		(!notAfter.IsZero() && expiry.After(notAfter)) {
		return liveevents.MediaGrant{}, "", liveevents.ErrUnavailable
	}
	return liveevents.MediaGrant{JoinURL: u.String(), ExpiresAt: expiry}, reference, nil
}

func (c *Client) Moderate(ctx context.Context, room liveevents.MediaRoom, identity, action string) error {
	if !c.ownsRoom(room) || strings.TrimSpace(identity) == "" {
		return liveevents.ErrUnavailable
	}
	if action != "mute" && action != "remove" {
		return liveevents.ErrInvalid
	}
	request := c.context(room)
	request["external_user_id_b64"] = base64.StdEncoding.EncodeToString([]byte(identity))
	request["idempotency_key"] = "apgic-r9-moderate-" + room.EventID + "-" + identity + "-" + action
	path := "/v1/participants/remove"
	if action == "mute" {
		path = "/v1/participants/update"
		request["audio_muted"] = true
	}
	result, err := c.request(ctx, "POST", path, request)
	if err != nil {
		return err
	}
	if action == "mute" && !yes(child(result, "participant"), "audio_muted") {
		return liveevents.ErrUnavailable
	}
	if action == "remove" && str(child(result, "acknowledgement"), "acknowledged_id") == "" {
		return liveevents.ErrUnavailable
	}
	return nil
}

// Attendance is a scoped transport observation, not proof of decoded media,
// consultation completion, or financial fulfillment. Never accept a missing,
// contradictory or another participant's response as this participant's fact.
func (c *Client) Attendance(ctx context.Context, room liveevents.MediaRoom, identity string) (liveevents.MediaParticipantFact, error) {
	if !c.ownsRoom(room) || strings.TrimSpace(identity) == "" {
		return liveevents.MediaParticipantFact{}, liveevents.ErrUnavailable
	}
	payload := c.context(room)
	external := base64.StdEncoding.EncodeToString([]byte(identity))
	payload["external_user_id_b64"] = external
	result, err := c.request(ctx, "POST", "/v1/attendance", payload)
	if err != nil {
		return liveevents.MediaParticipantFact{}, err
	}
	return decodeAttendance(child(result, "attendance"), external)
}

func providerInteger(row map[string]any, key string, max int64) (int64, bool) {
	raw, ok := row[key].(json.Number)
	if !ok {
		return 0, false
	}
	value, err := raw.Int64()
	return value, err == nil && value >= 0 && value <= max
}

func attendanceOptionalTime(row map[string]any, key string) (int64, bool) {
	value, exists := row[key]
	if !exists {
		return 0, false
	}
	if value == nil { // the UCR JSON contract emits explicit null for absent times
		return 0, true
	}
	ms, valid := providerInteger(row, key, 9_007_199_254_740_991)
	return ms, valid && ms > 0
}

func decodeAttendance(response map[string]any, external string) (liveevents.MediaParticipantFact, error) {
	const maxExact = 9_007_199_254_740_991
	const maxCount = 2_147_483_647 // canonical PostgreSQL integer columns
	invalid := func() (liveevents.MediaParticipantFact, error) {
		return liveevents.MediaParticipantFact{}, fmt.Errorf("UCR attendance evidence invalid: %w", liveevents.ErrUnavailable)
	}
	if external == "" || str(response, "external_user_id_b64") != external {
		return invalid()
	}
	count, countOK := providerInteger(response, "join_count", maxCount)
	reconnect, reconnectOK := providerInteger(response, "reconnect_count", maxCount)
	mediaCount, mediaOK := providerInteger(response, "media_ready_count", maxCount)
	duration, durationOK := providerInteger(response, "total_connected_seconds", maxExact)
	current, currentOK := providerInteger(response, "current_connected_seconds", maxExact)
	firstJoin, joinOK := attendanceOptionalTime(response, "first_join_at_unix_ms")
	firstMedia, firstMediaOK := attendanceOptionalTime(response, "first_media_ready_at_unix_ms")
	lastLeave, leaveOK := attendanceOptionalTime(response, "last_leave_at_unix_ms")
	connected, connectedOK := response["connected"].(bool)
	if !countOK || !reconnectOK || !mediaOK || !durationOK || !currentOK || !joinOK ||
		!firstMediaOK || !leaveOK || !connectedOK || current > duration || (!connected && current != 0) ||
		mediaCount > count+reconnect || (mediaCount == 0) != (firstMedia == 0) ||
		(count == 0) != (firstJoin == 0) ||
		(count == 0 && (connected || duration != 0 || lastLeave != 0 || reconnect != 0 || mediaCount != 0)) ||
		(firstMedia != 0 && firstMedia < firstJoin) || (lastLeave != 0 && lastLeave < firstJoin) ||
		(count > 0 && !connected && (lastLeave == 0 || firstMedia > lastLeave || duration > (lastLeave-firstJoin)/1000)) ||
		count > int64(^uint(0)>>1) || mediaCount > int64(^uint(0)>>1) {
		return invalid()
	}
	fact := liveevents.MediaParticipantFact{
		Joined: count > 0, MediaReady: mediaCount > 0,
		JoinCount: int(count), ReconnectCount: int(reconnect), MediaReadyCount: int(mediaCount), ConnectedSeconds: duration,
	}
	if firstJoin > 0 {
		fact.FirstJoinedAt = time.UnixMilli(firstJoin).UTC()
	}
	if firstMedia > 0 {
		fact.FirstMediaReadyAt = time.UnixMilli(firstMedia).UTC()
	}
	return fact, nil
}
