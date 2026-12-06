package price

import "testing"

func TestPriceMethod_Label(t *testing.T) {
	for _, tt := range []struct {
		method PriceMethod
		want   string
	}{
		{PriceExchange, "暗号資産取引所"},
		{PriceSource, "価格の情報源"},
		{PriceEstimate, "推定"},
		{PriceFixed, "固定"},
		{PriceManual, "手動入力"},
		{PriceMethod("unknown"), "unknown"},
	} {
		if got := tt.method.Label(); got != tt.want {
			t.Errorf("PriceMethod(%q).Label() = %q, want %q", tt.method, got, tt.want)
		}
	}
}

func TestRecordMethod_Label(t *testing.T) {
	for _, tt := range []struct {
		method RecordMethod
		want   string
	}{
		{RecordAutomatic, "自動取得"},
		{RecordManual, "手動入力"},
		{RecordImport, "インポート"},
		{RecordMethod("unknown"), "unknown"},
	} {
		if got := tt.method.Label(); got != tt.want {
			t.Errorf("RecordMethod(%q).Label() = %q, want %q", tt.method, got, tt.want)
		}
	}
}
