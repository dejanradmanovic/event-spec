package codegen_test

import (
	"testing"

	"github.com/dejanradmanovic/event-spec/codegen"
)

func TestToSnakeCase(t *testing.T) {
	tests := []struct{ in, want string }{
		{"product_viewed", "product_viewed"},
		{"product-viewed", "product_viewed"},
		{"Product Viewed", "product_viewed"},
		{"PRODUCT_ID", "product_id"},
		{"__leading__trailing__", "leading_trailing"},
		{"currency", "currency"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := codegen.ToSnakeCase(tt.in); got != tt.want {
			t.Errorf("ToSnakeCase(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
