package manager

import (
	"context"
	"testing"

	"github.com/levinishka/go-googlefinance/internal/cache"
)

func TestNewGoogleFinanceManager_NilConfig(t *testing.T) {
	m, err := NewGoogleFinanceManager(nil)
	if err == nil {
		t.Fatal("expected error for nil config, got nil")
	}
	if m != nil {
		t.Fatal("expected manager to be nil on error")
	}
}

func TestValidateTicker(t *testing.T) {
	valid := []string{"VTI", "NASDAQ:GOOG", "BRK.A", "BF-B", "NO_TICKER", " AAPL "}
	for _, ticker := range valid {
		if err := validateTicker(ticker); err != nil {
			t.Errorf("validateTicker(%q) unexpected error: %v", ticker, err)
		}
	}

	invalid := []string{"", "   ", `AAPL"`, `VTI", "name")`, "VTI\n=IMPORTDATA()", "VTI\x00"}
	for _, ticker := range invalid {
		if err := validateTicker(ticker); err == nil {
			t.Errorf("validateTicker(%q) expected error, got nil", ticker)
		}
	}
}

func TestFormatSheetRange(t *testing.T) {
	tests := []struct {
		sheetName string
		startCol  string
		endCol    string
		rows      int
		want      string
	}{
		{"price", "A", "C", 4, "price!A1:C4"},
		{"price", "A", "A", 2, "price!A1:A2"},
		{"stock_prices", "D", "F", 2, "stock_prices!D1:F2"},
		{"My Sheet", "A", "C", 3, "'My Sheet'!A1:C3"},
		{"O'Brien", "G", "I", 1, "'O''Brien'!G1:I1"},
	}

	for _, tc := range tests {
		got := formatSheetRange(tc.sheetName, tc.startCol, tc.endCol, tc.rows)
		if got != tc.want {
			t.Errorf("formatSheetRange(%q, %q, %q, %d) = %q, want %q", tc.sheetName, tc.startCol, tc.endCol, tc.rows, got, tc.want)
		}
	}
}

func TestParseAssetRow(t *testing.T) {
	tests := []struct {
		name      string
		row       []any
		wantInfo  AssetInfo
		wantValid bool
	}{
		{
			name: "valid row with strings",
			row:  []any{"285.42", "Vanguard Total Stock Market ETF", "USD"},
			wantInfo: AssetInfo{
				Price:    285.42,
				Name:     "Vanguard Total Stock Market ETF",
				Currency: "USD",
			},
			wantValid: true,
		},
		{
			name: "valid row with unformatted float64 >= 1000",
			row:  []any{12345.67, "Berkshire Hathaway Inc.", "USD"},
			wantInfo: AssetInfo{
				Price:    12345.67,
				Name:     "Berkshire Hathaway Inc.",
				Currency: "USD",
			},
			wantValid: true,
		},
		{
			name: "invalid ticker with #N/A across all columns",
			row:  []any{"#N/A", "#N/A", "#N/A"},
			wantInfo: AssetInfo{
				Price:    -1,
				Name:     "",
				Currency: "",
			},
			wantValid: false,
		},
		{
			name: "partial short row missing currency",
			row:  []any{"100.5", "Some Asset"},
			wantInfo: AssetInfo{
				Price:    100.5,
				Name:     "Some Asset",
				Currency: "",
			},
			wantValid: true,
		},
		{
			name: "empty row",
			row:  nil,
			wantInfo: AssetInfo{
				Price:    -1,
				Name:     "",
				Currency: "",
			},
			wantValid: false,
		},
		{
			name: "sheet error tokens in name and currency",
			row:  []any{"50.0", "#ERROR!", "#VALUE!"},
			wantInfo: AssetInfo{
				Price:    50.0,
				Name:     "",
				Currency: "",
			},
			wantValid: true,
		},
		{
			name: "loading token in price",
			row:  []any{"Loading...", "Test Corp", "EUR"},
			wantInfo: AssetInfo{
				Price:    -1,
				Name:     "Test Corp",
				Currency: "EUR",
			},
			wantValid: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotInfo, gotValid := parseAssetRow(tc.row)
			if gotValid != tc.wantValid {
				t.Errorf("parseAssetRow(%v) valid = %v, want %v", tc.row, gotValid, tc.wantValid)
			}
			if gotInfo != tc.wantInfo {
				t.Errorf("parseAssetRow(%v) info = %+v, want %+v", tc.row, gotInfo, tc.wantInfo)
			}
		})
	}
}

func TestHasLoadingValues(t *testing.T) {
	tests := []struct {
		name   string
		values [][]any
		want   bool
	}{
		{
			name:   "no loading values",
			values: [][]any{{"100.0", "Apple Inc.", "USD"}},
			want:   false,
		},
		{
			name:   "contains Loading...",
			values: [][]any{{"100.0", "Loading...", "USD"}},
			want:   true,
		},
		{
			name:   "contains #LOADING... with whitespace",
			values: [][]any{{" #LOADING... ", "Apple Inc.", "USD"}},
			want:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasLoadingValues(tc.values); got != tc.want {
				t.Errorf("hasLoadingValues(%v) = %v, want %v", tc.values, got, tc.want)
			}
		})
	}
}

func TestNormalizeCurrencyCode(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"USD", "USD"},
		{"eur", "EUR"},
		{" gbp ", "GBP"},
		{"jPy", "JPY"},
	}
	for _, tc := range valid {
		got, err := normalizeCurrencyCode(tc.in)
		if err != nil {
			t.Errorf("normalizeCurrencyCode(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("normalizeCurrencyCode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{"", "   ", "US", "USDD", "123", "US1", "US$", `US"`, "US\n", "US\x00"}
	for _, code := range invalid {
		if _, err := normalizeCurrencyCode(code); err == nil {
			t.Errorf("normalizeCurrencyCode(%q) expected error, got nil", code)
		}
	}
}

func TestParseFXRow(t *testing.T) {
	tests := []struct {
		name      string
		row       []any
		wantRate  float64
		wantValid bool
	}{
		{
			name:      "float64 value",
			row:       []any{0.9234},
			wantRate:  0.9234,
			wantValid: true,
		},
		{
			name:      "numeric string",
			row:       []any{"154.32"},
			wantRate:  154.32,
			wantValid: true,
		},
		{
			name:      "#N/A error",
			row:       []any{"#N/A"},
			wantRate:  -1.0,
			wantValid: false,
		},
		{
			name:      "Loading...",
			row:       []any{"Loading..."},
			wantRate:  -1.0,
			wantValid: false,
		},
		{
			name:      "empty row",
			row:       nil,
			wantRate:  -1.0,
			wantValid: false,
		},
		{
			name:      "nil cell",
			row:       []any{nil},
			wantRate:  -1.0,
			wantValid: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotRate, gotValid := parseFXRow(tc.row)
			if gotValid != tc.wantValid {
				t.Errorf("parseFXRow(%v) valid = %v, want %v", tc.row, gotValid, tc.wantValid)
			}
			if gotRate != tc.wantRate {
				t.Errorf("parseFXRow(%v) rate = %v, want %v", tc.row, gotRate, tc.wantRate)
			}
		})
	}
}

func TestReadFXRatesContext_SameCurrencyCacheAndValidation(t *testing.T) {
	c, err := cache.NewCache[AssetInfo](100, 300)
	if err != nil {
		t.Fatalf("NewCache failed: %v", err)
	}
	c.Set("CURRENCY:USDEUR", AssetInfo{Price: 0.92})

	m := &GoogleFinanceManager{cache: c}

	t.Run("empty input", func(t *testing.T) {
		got, err := m.ReadFXRatesContext(context.Background(), nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("expected empty map, got %v", got)
		}
	})

	t.Run("same currency and cached pairs", func(t *testing.T) {
		p1 := CurrencyPair{From: "USD", To: "USD"}
		p2 := CurrencyPair{From: "eur", To: "EUR"}
		p3 := CurrencyPair{From: "USD", To: "EUR"}
		p4 := CurrencyPair{From: "usd", To: "eur"}

		got, err := m.ReadFXRatesContext(context.Background(), []CurrencyPair{p1, p2, p3, p4})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got[p1] != 1.0 {
			t.Errorf("got[%+v] = %v, want 1.0", p1, got[p1])
		}
		if got[p2] != 1.0 {
			t.Errorf("got[%+v] = %v, want 1.0", p2, got[p2])
		}
		if got[p3] != 0.92 {
			t.Errorf("got[%+v] = %v, want 0.92", p3, got[p3])
		}
		if got[p4] != 0.92 {
			t.Errorf("got[%+v] = %v, want 0.92", p4, got[p4])
		}
	})

	t.Run("invalid currency code", func(t *testing.T) {
		if _, err := m.ReadFXRatesContext(context.Background(), []CurrencyPair{{From: "US", To: "EUR"}}); err == nil {
			t.Fatal("expected error for invalid From currency code, got nil")
		}
		if _, err := m.ReadFXRatesContext(context.Background(), []CurrencyPair{{From: "USD", To: "EU1"}}); err == nil {
			t.Fatal("expected error for invalid To currency code, got nil")
		}
	})
}
