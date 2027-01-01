package cli

import (
	"reflect"
	"slices"
	"testing"

	"github.com/radix29/gosqlpackage/dac/compare"
)

// Each option of package compare but Normalize, a connection, is a property, with the same default.
func TestCompareOptions(t *testing.T) {
	for f, v := range reflect.ValueOf(compare.DefaultOptions()).Fields() {
		if f.Name == "Normalize" {
			continue
		}
		i := slices.IndexFunc(properties, func(p property) bool { return p.name == f.Name && p.actions&deploys == deploys })
		if i < 0 {
			t.Errorf("no property %s", f.Name)
			continue
		}
		if got := v.Bool(); got != (properties[i].def == "True") {
			t.Errorf("%s is %v, want %s", f.Name, got, properties[i].def)
		}
	}
}
