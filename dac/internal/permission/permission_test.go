package permission

import "testing"

func TestNames(t *testing.T) {
	if len(numbers) != len(names) {
		t.Errorf("%d names, %d of them different", len(names), len(numbers))
	}
	for n, name := range names {
		if Number(name) != n || Name(n) != name {
			t.Errorf("%d %s: %d, %s", n, name, Number(name), Name(n))
		}
	}
	if Number("FLY") != 0 || Name(0) != "" {
		t.Error("a permission that is not there")
	}
	if got := Word("CREATE DATABASE DDL EVENT NOTIFICATION"); got != "CreateDatabaseDdlEventNotification" {
		t.Error(got)
	}
}
