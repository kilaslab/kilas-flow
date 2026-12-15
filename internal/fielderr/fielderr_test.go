package fielderr_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/kilaslab/kilas-flow/internal/fielderr"
)

func TestOfKeepsOneRefusalInItsOwnShape(t *testing.T) {
	t.Parallel()
	if err := fielderr.Of(nil); err != nil {
		t.Fatalf("Of(nil) = %v, want nil", err)
	}
	one := fielderr.New("fields.a", "A is wrong.")
	if err := fielderr.Of([]*fielderr.Error{one}); err != one {
		t.Fatalf("Of(one) = %#v, want the entry itself", err)
	}
}

func TestAListReadsAsItsFirstRefusalAndCarriesEvery(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("update: %w", fielderr.Of([]*fielderr.Error{
		fielderr.New("fields.a", "A is wrong."), fielderr.New("fields.b", "B is wrong."),
	}))
	var first *fielderr.Error
	if !errors.As(err, &first) || first.Field != "fields.a" {
		t.Fatalf("errors.As(*Error) = %v, want the first entry", first)
	}
	var list fielderr.List
	if !errors.As(err, &list) || len(list) != 2 || list[1].Field != "fields.b" {
		t.Fatalf("errors.As(List) = %v, want both entries", list)
	}
	if got := list.Error(); got != "A is wrong. B is wrong." {
		t.Fatalf("Error() = %q", got)
	}
}
