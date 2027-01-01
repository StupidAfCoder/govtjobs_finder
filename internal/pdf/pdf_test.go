package pdf

import (
	"strings"
	"testing"
)

func TestReportCitesPagesAndFlagsDates(t *testing.T) {
	r := Report([]string{"Last date to apply: 10/02/2027", "Age limit: 28 years\nLast date for fee: 12/02/2027"}, 5)
	for _, want := range []string{"[p.2] Age limit", "10/02/2027 (p.1)", "12/02/2027 (p.2)"} {
		if !strings.Contains(r, want) {
			t.Fatalf("missing %q in %s", want, r)
		}
	}
}
