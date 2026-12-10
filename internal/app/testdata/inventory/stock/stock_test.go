package stock

import (
	"errors"
	"slices"
	"testing"
)

func TestAdd(t *testing.T) {
	s := NewStore()
	s.Add("bolt", "Hex bolt", 12)
	item, err := s.find("bolt")
	if err != nil {
		t.Fatal(err)
	}
	if item.SKU != "bolt" || item.Quantity != 12 {
		t.Errorf("stored %+v, want SKU bolt with quantity 12", item)
	}
}

func TestRestock(t *testing.T) {
	s := NewStore()
	s.Add("nut", "Wing nut", 1)
	if err := s.Restock("nut", 4); err != nil {
		t.Fatal(err)
	}
	if item, _ := s.find("nut"); item.Quantity != 5 {
		t.Errorf("quantity = %d, want 5", item.Quantity)
	}
}

func TestRestockUnknownSKU(t *testing.T) {
	err := NewStore().Restock("washer", 1)
	if !errors.Is(err, ErrUnknownSKU) {
		t.Errorf("Restock = %v, want ErrUnknownSKU", err)
	}
}

func TestInStock(t *testing.T) {
	s := NewStore()
	s.Add("nut", "Wing nut", 2)
	if !s.InStock("nut") {
		t.Error("nut is not in stock")
	}
}

func TestDrain(t *testing.T) {
	s := NewStore()
	s.Add("gear", "Spur gear", 3)
	if got := s.Drain("gear"); got != 3 {
		t.Errorf("Drain = %d, want 3", got)
	}
}

func TestSortedSKUs(t *testing.T) {
	got := SortedSKUs([]Item{{SKU: "c"}, {SKU: "a"}, {SKU: "b"}})
	if want := []string{"a", "b", "c"}; !slices.Equal(got, want) {
		t.Errorf("SortedSKUs = %v, want %v", got, want)
	}
}

func TestLabel(t *testing.T) {
	if got := Label("hw"); got != "Hardware" {
		t.Errorf("Label(hw) = %q, want Hardware", got)
	}
}
