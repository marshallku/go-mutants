// Package stock tracks item quantities in a warehouse.
package stock

import (
	"errors"
	"fmt"
	"log"
	"slices"
)

var ErrUnknownSKU = errors.New("unknown sku")

type Item struct {
	SKU      string
	Name     string
	Quantity int
}

type Store struct {
	items   map[string]*Item
	history []string
}

func NewStore() *Store {
	return &Store{items: map[string]*Item{}}
}

func (s *Store) Add(sku, name string, qty int) {
	s.items[sku] = &Item{SKU: sku, Name: name, Quantity: qty}
}

func (s *Store) Restock(sku string, qty int) error {
	item, err := s.find(sku)
	if err != nil {
		return err
	}
	item.Quantity += qty
	entry := fmt.Sprintf("restock %s +%d", sku, qty)
	s.note(entry)
	log.Printf("restocked %s", sku)
	return nil
}

func (s *Store) InStock(sku string) bool {
	item, err := s.find(sku)
	if err != nil {
		return false
	}
	return !item.empty()
}

// Drain takes one unit at a time until the item is empty and returns how many it took.
func (s *Store) Drain(sku string) int {
	item := s.items[sku]
	taken := 0
	for !item.empty() {
		item.Quantity--
		taken++
	}
	return taken
}

func (s *Store) History() []string {
	return s.history
}

func SortedSKUs(items []Item) []string {
	skus := make([]string, 0, len(items))
	for _, item := range items {
		skus = append(skus, item.SKU)
	}
	slices.Sort(skus)
	return skus
}

func (s *Store) note(entry string) {
	s.history = append(s.history, entry)
}

func (s *Store) find(sku string) (*Item, error) {
	item, ok := s.items[sku]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownSKU, sku)
	}
	return item, nil
}

func (i *Item) empty() bool {
	if i.Quantity <= 0 {
		return true
	}
	return false
}
