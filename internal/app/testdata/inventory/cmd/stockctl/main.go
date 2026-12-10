// Command stockctl prints whether a demo item is in stock.
package main

import (
	"fmt"

	"example.com/inventory/stock"
)

func main() {
	store := stock.NewStore()
	store.Add("bolt", "Hex bolt", 12)
	fmt.Println(store.InStock("bolt"))
}
