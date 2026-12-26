package permissions

import "testing"

func TestClassify(t *testing.T) {
	tests := []struct {
		action Action
		want   Tier
	}{
		{ReadUserMessage, Automatic},
		{NetworkAccess, Approval},
		{SearchWeb, Approval},
		{ReadFile, HighRiskApproval},
		{ModifyFile, HighRiskApproval},
		{RunShellCommand, HighRiskApproval},
		{ModifyCart, HighRiskApproval},
		{Action("unclassified_action"), Blocked},
	}
	for _, tt := range tests {
		if got := Classify(tt.action); got != tt.want {
			t.Errorf("action %q tier = %v, want %v", tt.action, got, tt.want)
		}
	}
}

func TestClassifyAllUsesStrictestTier(t *testing.T) {
	if got := ClassifyAll(NetworkAccess, ReadFile); got != HighRiskApproval {
		t.Fatalf("network and file read tier = %v, want higher-risk approval", got)
	}
	if got := ClassifyAll(NetworkAccess, Action("unknown")); got != Blocked {
		t.Fatalf("network and unknown action tier = %v, want blocked", got)
	}
	if got := ClassifyAll(); got != Blocked {
		t.Fatalf("empty action tier = %v, want blocked", got)
	}
}
