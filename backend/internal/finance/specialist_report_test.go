package finance

import (
	"errors"
	"testing"
)

func TestSpecialistReportPeriodUTC(t *testing.T) {
	for _, test := range []struct {
		from, until string
		valid       bool
	}{
		{"2026-01-01", "2026-01-02", true}, {"2024-02-29", "2025-03-01", true}, {"2026-01-01", "2027-01-03", false},
		{"2026-02-29", "2026-03-01", false}, {"2026-01-02", "2026-01-02", false}, {"2026-01-02", "2026-01-01", false}, {"2026-01-01T00:00:00Z", "2026-01-02", false},
	} {
		start, end, err := ParseSpecialistReportPeriod(test.from, test.until)
		if test.valid {
			if err != nil || start.Location().String() != "UTC" || end.Location().String() != "UTC" {
				t.Fatalf("%+v %v", test, err)
			}
		} else if !errors.Is(err, ErrReportInvalid) {
			t.Fatalf("invalid %+v: %v", test, err)
		}
	}
}
