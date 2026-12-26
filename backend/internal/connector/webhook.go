package connector

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

var (
	ErrInvalidWebhook          = errors.New("invalid connector webhook envelope")
	ErrWebhookKeyUnavailable   = errors.New("connector webhook public key is unavailable")
	ErrWebhookSignatureInvalid = errors.New("connector webhook signature is invalid")
	ErrWebhookSequenceGap      = errors.New("connector webhook sequence gap")
	ErrWebhookSequenceStale    = errors.New("connector webhook sequence stale")
)

type WebhookEnvelope struct {
	ConnectorInstanceID string          `json:"connector_instance_id"`
	ExternalEventID     string          `json:"external_event_id"`
	StreamID            string          `json:"stream_id"`
	Sequence            uint64          `json:"sequence"`
	KeyID               string          `json:"key_id"`
	OccurredAt          time.Time       `json:"occurred_at"`
	Payload             json.RawMessage `json:"payload"`
	Signature           string          `json:"signature"`
}

// DecodeWebhookObject parses a single canonical signed JSON object without
// last-key-wins or Go's case-insensitive field aliases. The signed payload
// must remain byte-for-byte unchanged for downstream verification and replay
// digests; do not reconstruct it by marshaling a decoded map.
func DecodeWebhookObject(raw []byte, target any) error {
	scan := json.NewDecoder(bytes.NewReader(raw))
	start, err := scan.Token()
	if err != nil || start != json.Delim('{') {
		return ErrInvalidWebhook
	}
	seen := make(map[string]struct{})
	for scan.More() {
		token, err := scan.Token()
		key, ok := token.(string)
		if err != nil || !ok || key == "" {
			return ErrInvalidWebhook
		}
		// The envelope and economic fact use lower snake_case JSON tags.
		// Reject non-ASCII and case aliases before typed decoding.
		for _, c := range key {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
				return ErrInvalidWebhook
			}
		}
		if _, duplicate := seen[key]; duplicate {
			return ErrInvalidWebhook
		}
		seen[key] = struct{}{}
		var value json.RawMessage
		if err := scan.Decode(&value); err != nil {
			return ErrInvalidWebhook
		}
	}
	end, err := scan.Token()
	if err != nil || end != json.Delim('}') {
		return ErrInvalidWebhook
	}
	if _, err := scan.Token(); err != io.EOF {
		return ErrInvalidWebhook
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return ErrInvalidWebhook
	}
	return nil
}

type webhookSigningPayload struct {
	ConnectorInstanceID string          `json:"connector_instance_id"`
	ExternalEventID     string          `json:"external_event_id"`
	StreamID            string          `json:"stream_id"`
	Sequence            uint64          `json:"sequence"`
	KeyID               string          `json:"key_id"`
	OccurredAt          time.Time       `json:"occurred_at"`
	Payload             json.RawMessage `json:"payload"`
}

type WebhookPublicKeyResolver interface {
	ResolveWebhookPublicKey(connectorInstanceID, keyID string) (ed25519.PublicKey, bool)
}

func (e WebhookEnvelope) Validate() error {
	if strings.TrimSpace(e.ConnectorInstanceID) == "" ||
		strings.TrimSpace(e.ExternalEventID) == "" ||
		strings.TrimSpace(e.StreamID) == "" ||
		e.Sequence == 0 ||
		strings.TrimSpace(e.KeyID) == "" ||
		e.OccurredAt.IsZero() ||
		len(e.Payload) == 0 ||
		!json.Valid(e.Payload) ||
		strings.TrimSpace(e.Signature) == "" {
		return ErrInvalidWebhook
	}
	return nil
}

func webhookSigningBytes(envelope WebhookEnvelope) ([]byte, error) {
	payload := webhookSigningPayload{
		ConnectorInstanceID: envelope.ConnectorInstanceID,
		ExternalEventID:     envelope.ExternalEventID,
		StreamID:            envelope.StreamID,
		Sequence:            envelope.Sequence,
		KeyID:               envelope.KeyID,
		OccurredAt:          envelope.OccurredAt,
		Payload:             envelope.Payload,
	}
	return json.Marshal(payload)
}

func VerifyWebhook(envelope WebhookEnvelope, resolver WebhookPublicKeyResolver) error {
	if err := envelope.Validate(); err != nil {
		return err
	}
	if resolver == nil {
		return ErrWebhookKeyUnavailable
	}
	publicKey, ok := resolver.ResolveWebhookPublicKey(envelope.ConnectorInstanceID, envelope.KeyID)
	if !ok || len(publicKey) != ed25519.PublicKeySize {
		return ErrWebhookKeyUnavailable
	}
	signature, err := base64.StdEncoding.DecodeString(envelope.Signature)
	if err != nil {
		return ErrWebhookSignatureInvalid
	}
	message, err := webhookSigningBytes(envelope)
	if err != nil {
		return ErrInvalidWebhook
	}
	if !ed25519.Verify(publicKey, message, signature) {
		return ErrWebhookSignatureInvalid
	}
	return nil
}

type DeliveryDecision string

const (
	DeliveryApply     DeliveryDecision = "APPLY"
	DeliveryDuplicate DeliveryDecision = "DUPLICATE"
	DeliveryStale     DeliveryDecision = "STALE"
	DeliveryDefer     DeliveryDecision = "DEFER"
)

func DecideDelivery(
	lastAppliedSequence uint64,
	appliedEventIDs map[string]struct{},
	envelope WebhookEnvelope,
) DeliveryDecision {
	if _, ok := appliedEventIDs[envelope.ExternalEventID]; ok {
		return DeliveryDuplicate
	}
	if envelope.Sequence <= lastAppliedSequence {
		return DeliveryStale
	}
	if envelope.Sequence == lastAppliedSequence+1 {
		return DeliveryApply
	}
	return DeliveryDefer
}
