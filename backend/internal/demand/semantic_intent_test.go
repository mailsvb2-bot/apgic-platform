package demand

import (
	"context"
	"errors"
	"testing"
)

type semanticTestInterpreter struct {
	topics []string
	err    error
}

func (f semanticTestInterpreter) Topics(context.Context, string, []string) ([]string, error) {
	return f.topics, f.err
}

func TestSemanticIntentConfirmationAndReadback(t *testing.T) {
	s := NewConformanceService(nil)
	s.ConfigureSemanticInterpreter(semanticTestInterpreter{topics: []string{"sleep", "invented", "sleep"}})
	i, err := s.CreateIntent("Ночи проходят без отдыха")
	if err != nil {
		t.Fatal(err)
	}
	if i.Status != "DRAFT" || i.DiagnosisAsserted || len(i.Topics) != 1 || i.Topics[0] != "sleep" || i.ReasonCodes[0] != ReasonInterpretationSemantic {
		t.Fatalf("unexpected draft: %+v", i)
	}
	if _, _, err := s.Matches(i.ID, "sleep"); !errors.Is(err, ErrNotConfirmed) {
		t.Fatalf("unconfirmed matching: %v", err)
	}
	if err := s.applyJourneySnapshotLocked(JourneySnapshot{Intents: []*Intent{i}}); err != nil {
		t.Fatal(err)
	}
	confirmed, err := s.ConfirmIntent(i.ID, []string{"career"}, nil, map[string]string{interpretationSourceKey: "forged"})
	if err != nil || confirmed.ReasonCodes[0] != ReasonInterpretationSemantic || confirmed.Topics[0] != "career" {
		t.Fatalf("confirmation lost provenance: %+v %v", confirmed, err)
	}
	s.ConfigureSemanticInterpreter(semanticTestInterpreter{err: errors.New("unavailable")})
	fallback, err := s.CreateIntent("тревога")
	if err != nil || fallback.ReasonCodes[len(fallback.ReasonCodes)-1] != ReasonInterpretationFallback || fallback.Topics[0] != "anxiety" {
		t.Fatalf("fallback: %+v %v", fallback, err)
	}
}
