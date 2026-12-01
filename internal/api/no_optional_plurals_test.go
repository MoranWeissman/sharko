package api

import (
	"fmt"
	"strings"
	"testing"
)

// LO-70: sentences a person reads never say "part(s)" or "label(s)".
func TestRepairSentencesHaveNoOptionalPlurals(t *testing.T) {
	for name, s := range map[string]string{
		"repairDoneConnectionChanged": repairDoneConnectionChanged,
		"repairDoneLabelsChanged":     repairDoneLabelsChanged,
	} {
		if strings.Contains(s, "(s)") {
			t.Errorf("%s still has an optional plural: %q", name, s)
		}
	}
	if got := fmt.Sprintf(repairDoneLabelsChanged, 1); !strings.Contains(got, "(labels changed: 1)") {
		t.Errorf("labels sentence = %q", got)
	}
	if got := fmt.Sprintf(repairDoneConnectionChanged, 2); !strings.Contains(got, "(parts changed: 2)") {
		t.Errorf("connection sentence = %q", got)
	}
	if got := plural(1, "label", "labels"); got != "1 label" {
		t.Errorf("plural(1) = %q", got)
	}
}
