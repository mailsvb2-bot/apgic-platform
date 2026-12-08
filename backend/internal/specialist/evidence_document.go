package specialist

import "net/http"

const MaxEvidenceDocumentBytes = 5 * 1024 * 1024

// EvidenceDocumentType is a bounded allowlist, not a malware-safety assertion.
// Files are private and served exclusively as attachments, never embedded.
func EvidenceDocumentType(payload []byte) (string, error) {
	if len(payload) == 0 || len(payload) > MaxEvidenceDocumentBytes {
		return "", ErrEvidenceInvalid
	}
	switch media := http.DetectContentType(payload); media {
	case "application/pdf", "image/jpeg", "image/png":
		return media, nil
	default:
		return "", ErrEvidenceInvalid
	}
}
