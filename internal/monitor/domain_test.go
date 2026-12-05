package monitor

import "testing"

func TestResult_Label(t *testing.T) {
	for _, tt := range []struct {
		result Result
		want   string
	}{
		{ResultSuccess, "成功"},
		{ResultFailure, "失敗"},
		{Result("unknown"), "unknown"},
	} {
		if got := tt.result.Label(); got != tt.want {
			t.Errorf("Result(%q).Label() = %q, want %q", tt.result, got, tt.want)
		}
	}
}
